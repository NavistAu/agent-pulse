package tui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"pulse/internal/memory"
	"pulse/internal/tmux"
)

// memSel marks a selection in the remembered section: memSel + the Claude session id. memWin marks
// a window's heading there: memWin + its WindowKey.
const (
	memSel = "mem:"
	memWin = "memw:"
)

func winKey(a memory.Agent) string { return memory.WindowKey(a.TmuxSess, a.Window) }

// byWindow splits remembered agents (sorted by window) into runs that share a window.
func byWindow(rs []memory.Agent) [][]memory.Agent {
	var out [][]memory.Agent
	for i := 0; i < len(rs); {
		j := i
		for j < len(rs) && winKey(rs[j]) == winKey(rs[i]) {
			j++
		}
		out = append(out, rs[i:j])
		i = j
	}
	return out
}

// label is what a remembered agent is called: its name, else its folder.
func label(a memory.Agent) string {
	if a.Name != "" {
		return a.Name
	}
	return filepath.Base(a.Cwd)
}

// rememberedLines draws the remembered section: one heading per window as it was, then its agents,
// each with its name, what it was about, and the person's last prompt to it.
func rememberedLines(rs []memory.Agent, about map[string]memory.About, sel string, now time.Time, w int) []Line {
	if len(rs) == 0 {
		return nil
	}
	out := []Line{{Text: faint.Render(" remembered " + strings.Repeat("─", max(0, w-len(" remembered "))))}}
	for _, win := range byWindow(rs) {
		a0 := win[0]
		id := memWin + winKey(a0)
		bar, name := windowColour(a0.Window)
		mark := " "
		if sel == id {
			mark = current.Render("›")
		}
		newest := a0.Seen
		for _, a := range win {
			newest = max(newest, a.Seen)
		}
		age := dur(now.Sub(time.UnixMilli(newest)))
		head := mark + fg(bar).Render("▌") + fg(name).Bold(true).Render(fmt.Sprintf("%s:%d %s", a0.TmuxSess, a0.Window, a0.WindowName)) +
			faint.Render(fmt.Sprintf(" · %d agent%s", len(win), plural(len(win))))
		out = append(out, Line{Text: fit(head, w-len(age)-2) + " " + faint.Render(age), Session: id})
		for _, a := range win {
			mark, style := "   ", dim
			if sel == memSel+a.Session {
				mark, style = " "+current.Render("› "), text
			}
			ab := about[a.Session]
			topic := ab.Topic
			if topic == "" {
				topic = a.Title
			}
			last := ab.Last
			if last == "" {
				last = a.Title
			}
			out = append(out,
				Line{Text: fit(mark+style.Render(label(a))+faint.Render(" · ")+style.Render(topic), w), Session: memSel + a.Session},
				Line{Text: "     " + faint.Render(fit(a.State+" · "+last, w-6)), Session: memSel + a.Session})
		}
	}
	return out
}

// inspectRemembered is the inspection pane for a remembered agent.
func inspectRemembered(a memory.Agent, ab memory.About, now time.Time, w int) []string {
	where := a.Cwd
	if a.Branch != "" {
		where += " · " + a.Branch
	}
	out := []string{
		text.Render(fit(fmt.Sprintf("%s · %s:%d.%d %s", label(a), a.TmuxSess, a.Window, a.Pane, a.WindowName), w)),
		dim.Render(fit(where, w)),
		dim.Render(fmt.Sprintf("last %s, seen %s ago · %s", a.State, dur(now.Sub(time.UnixMilli(a.Seen))), a.Model)),
	}
	if ab.Topic != "" {
		out = append(out, text.Render(fit(ab.Topic, w)))
	}
	if a.Title != "" {
		out = append(out, faint.Render(fit("first: "+a.Title, w)))
	}
	if ab.Last != "" && ab.Last != a.Title {
		out = append(out, faint.Render(fit("last: "+ab.Last, w)))
	}
	return append(out, "",
		dim.Render("r resume · R its window · ^R its session · A everything"),
		dim.Render("x forget · X its window · ^X its session"))
}

// inspectWindow is the inspection pane for a remembered window's heading.
func inspectWindow(win []memory.Agent, about map[string]memory.About, w int) []string {
	a0 := win[0]
	out := []string{text.Render(fit(fmt.Sprintf("remembered window · %s:%d %s", a0.TmuxSess, a0.Window, a0.WindowName), w))}
	for _, a := range win {
		topic := about[a.Session].Topic
		if topic == "" {
			topic = a.Title
		}
		out = append(out, dim.Render(fit(fmt.Sprintf(".%d %s · %s", a.Pane, label(a), topic), w)))
	}
	return append(out, "", dim.Render("⏎/r resume the window as it was · x forget it"))
}

// scope picks the remembered agents a key acts on: the one selected ("agent"), its window, its
// tmux session, or all.
func scope(rs []memory.Agent, sel memory.Agent, level string) []memory.Agent {
	var out []memory.Agent
	for _, a := range rs {
		switch level {
		case "agent":
			if a.Session == sel.Session {
				out = append(out, a)
			}
		case "window":
			if winKey(a) == winKey(sel) {
				out = append(out, a)
			}
		case "session":
			if a.TmuxSess == sel.TmuxSess {
				out = append(out, a)
			}
		default:
			out = append(out, a)
		}
	}
	return out
}

// freshCommand starts a new Claude session from the handover the mod saved for session: the
// way back to the old one stays in the handover's first line and in `r` once it is remembered.
func freshCommand(session string) string {
	return fmt.Sprintf(`claude "Read ~/.local/state/pulse/handover/%s.md and continue the work it hands over. The earlier session is claude --resume %s if you need its detail."`, session, session)
}

// rebuilds groups agents into the windows to bring back. A window whose every remembered agent
// comes back is rebuilt pane for pane as it was (its shells and sidebar too) under its remembered
// layout; otherwise it gets one `claude --resume` per agent, in pane order, and tmux's layout.
func rebuilds(as, remembered []memory.Agent, mem memory.Memory) []tmux.Rebuild {
	count := map[string]int{}
	for _, a := range remembered {
		count[winKey(a)]++
	}
	by := map[string][]memory.Agent{}
	for _, a := range as {
		by[winKey(a)] = append(by[winKey(a)], a)
	}
	keys := make([]string, 0, len(by))
	for k := range by {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]tmux.Rebuild, 0, len(keys))
	for _, k := range keys {
		win := by[k]
		sort.Slice(win, func(i, j int) bool { return win[i].Pane < win[j].Pane })
		b := tmux.Rebuild{Session: win[0].TmuxSess, Window: win[0].Window, WindowName: win[0].WindowName}
		resume := func(a memory.Agent) tmux.RebuildPane {
			cmd := "claude --resume " + a.Session
			if a.Host == "agy" {
				cmd = "agy --resume " + a.Session
			}
			return tmux.RebuildPane{Cwd: a.Cwd, Command: cmd}
		}
		if slots := mem.Slots[k]; len(slots) > 0 && len(win) == count[k] {
			at := map[string]memory.Agent{}
			var extra []memory.Agent // no slot of its own: an older agent of a pane since reused
			for _, a := range win {
				if _, dup := at[a.PaneID]; dup {
					extra = append(extra, a)
				} else {
					at[a.PaneID] = a
				}
			}
			for _, s := range slots {
				if a, ok := at[s.ID]; ok {
					b.Panes = append(b.Panes, resume(a))
					delete(at, s.ID)
				} else {
					b.Panes = append(b.Panes, tmux.RebuildPane{Cwd: s.Cwd, Command: s.Command, Sidebar: s.Sidebar})
				}
			}
			for _, a := range win {
				if _, left := at[a.PaneID]; left && at[a.PaneID].Session == a.Session {
					extra = append(extra, a)
				}
			}
			if len(extra) == 0 { // every agent had its slot: the panes match the layout
				b.Layout = mem.Layouts[k]
			}
			for _, a := range extra {
				b.Panes = append(b.Panes, resume(a))
			}
		} else {
			for _, a := range win {
				b.Panes = append(b.Panes, resume(a))
			}
		}
		out = append(out, b)
	}
	return out
}

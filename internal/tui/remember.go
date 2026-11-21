package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"pulse/internal/memory"
	"pulse/internal/tmux"
)

// memSel marks a selection in the remembered section: memSel + the Claude session id.
const memSel = "mem:"

// rememberedLines draws the remembered section: agents in memory with no live session, greyed,
// with where they were, their folder, title, last state and age.
func rememberedLines(rs []memory.Agent, sel string, now time.Time, w int) []Line {
	if len(rs) == 0 {
		return nil
	}
	title := faint.Render(" remembered ")
	out := []Line{{Text: title + faint.Render(strings.Repeat("─", max(0, w-len(" remembered "))))}}
	for _, a := range rs {
		mark := "  "
		style := dim
		if sel == memSel+a.Session {
			mark, style = current.Render("› "), text
		}
		where := fmt.Sprintf("%s:%d.%d", a.TmuxSess, a.Window, a.Pane)
		age := dur(now.Sub(time.UnixMilli(a.Seen)))
		head := mark + style.Render(where+" "+a.WindowName+"  "+project(a.Cwd))
		out = append(out,
			Line{Text: fit(head, w-len(age)-2) + " " + faint.Render(age), Session: memSel + a.Session},
			Line{Text: "    " + faint.Render(fit(a.State+" · "+a.Title, w-5)), Session: memSel + a.Session})
	}
	return out
}

// inspectRemembered is the inspection pane for a remembered agent.
func inspectRemembered(a memory.Agent, now time.Time, w int) []string {
	return []string{
		text.Render(fmt.Sprintf("remembered · %s:%d.%d %s", a.TmuxSess, a.Window, a.Pane, a.WindowName)),
		dim.Render(a.Cwd),
		dim.Render(fmt.Sprintf("last %s, seen %s ago · %s", a.State, dur(now.Sub(time.UnixMilli(a.Seen))), a.Model)),
		faint.Render(fit(a.Title, w)),
		"",
		dim.Render("r resume · R its window · ^R its session · A everything"),
		dim.Render("x forget · X its window · ^X its session"),
	}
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
			if a.TmuxSess == sel.TmuxSess && a.Window == sel.Window {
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

// rebuilds groups agents into the windows to bring back, each with its remembered layout and one
// `claude --resume` per pane, panes in their old order. A layout for another pane count fails in
// Resume, so a window brought back in part keeps tmux's own.
func rebuilds(as []memory.Agent, layouts map[string]string) []tmux.Rebuild {
	by := map[string]*tmux.Rebuild{}
	var keys []string
	sort.Slice(as, func(i, j int) bool { return as[i].Pane < as[j].Pane })
	for _, a := range as {
		k := memory.WindowKey(a.TmuxSess, a.Window)
		b, ok := by[k]
		if !ok {
			b = &tmux.Rebuild{Session: a.TmuxSess, Window: a.Window, WindowName: a.WindowName, Layout: layouts[k]}
			by[k] = b
			keys = append(keys, k)
		}
		b.Panes = append(b.Panes, tmux.RebuildPane{Cwd: a.Cwd, Command: "claude --resume " + a.Session})
	}
	sort.Strings(keys)
	out := make([]tmux.Rebuild, 0, len(keys))
	for _, k := range keys {
		out = append(out, *by[k])
	}
	return out
}

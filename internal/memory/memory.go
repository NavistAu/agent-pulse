// Package memory keeps what was running where, so a tmux server lost to a crash or a reboot can be
// rebuilt: each Claude session's tmux session, window and pane, its folder and last state, and each
// window's layout and panes. The sidebars write it as records arrive; it outlives the records' 15 s TTL.
package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"pulse/internal/record"
	"pulse/internal/tmux"
)

// Keep is how long an entry with no live session stays remembered before it is dropped by itself.
const Keep = 7 * 24 * time.Hour

// Agent is one Claude or Antigravity session as last seen in its pane.
type Agent struct {
	Session    string `json:"session"`        // session id, for claude/agy --resume
	Host       string `json:"host,omitempty"` // "" or "claude" for Claude Code; "agy" for Antigravity CLI
	TmuxSess   string `json:"tmuxSession"`
	Window     int    `json:"window"`
	WindowName string `json:"windowName"`
	Pane       int    `json:"pane"` // pane index in its window
	PaneID     string `json:"paneId"`
	Cwd        string `json:"cwd"`
	Branch     string `json:"branch,omitempty"`
	Name       string `json:"name,omitempty"` // the pane's tag or tmux-bridge name, else the name agents message it by
	Title      string `json:"title"`          // the person's first prompt
	State      string `json:"state"`
	Model      string `json:"model"`
	Parked     bool   `json:"parked"`
	Seen       int64  `json:"seen"` // epoch ms, to the minute
}

// Slot is one pane of a remembered window, Claude's or not, so the window comes back whole and its
// layout (which counts every pane) applies.
type Slot struct {
	Index   int    `json:"index"`
	ID      string `json:"id"`
	Cwd     string `json:"cwd"`
	Command string `json:"command,omitempty"` // a sidebar's start command; "" for a shell or Claude
	Sidebar bool   `json:"sidebar,omitempty"`
}

// Memory is the whole file. Layouts are tmux window_layout strings and Slots every pane, by WindowKey.
type Memory struct {
	Agents  map[string]Agent  `json:"agents"`
	Layouts map[string]string `json:"layouts"`
	Slots   map[string][]Slot `json:"slots"`
}

func WindowKey(tmuxSess string, window int) string {
	return tmuxSess + ":" + itoa(window)
}

func itoa(n int) string { return strconv.Itoa(n) }

// Path is ~/.local/state/pulse/memory.json.
func Path() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "pulse", "memory.json")
}

// Load reads the file; a missing or unreadable one is an empty memory.
func Load(path string) Memory {
	m := Memory{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m.Agents == nil {
		m.Agents = map[string]Agent{}
	}
	if m.Layouts == nil {
		m.Layouts = map[string]string{}
	}
	if m.Slots == nil {
		m.Slots = map[string][]Slot{}
	}
	return m
}

// Save writes the file whole through a rename, so a reader never sees half of it. It writes only
// when the content changed: every sidebar saves on every record.
func Save(path string, m Memory) error {
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".memory-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	return os.Rename(tmp.Name(), path)
}

// Note records every live session that sits in a known pane, with its window's layout and panes,
// and drops entries past Keep, entries whose pane another live session now holds, and entries the
// person ended on purpose since they were last seen (exited: session id → when, epoch ms).
func Note(m Memory, recs []record.Record, panes map[string]tmux.Pane, exited map[string]int64, now time.Time) {
	held := map[string]string{} // "tmux session:window.pane pane-id" → the live Claude session there (/clear, a new claude)
	live := map[string]bool{}
	for _, r := range recs {
		live[r.Session] = true
		if r.Tmux == nil {
			continue
		}
		p, ok := panes[r.Tmux.Pane]
		if !ok {
			continue
		}
		k := WindowKey(p.Session, p.Window)
		held[k+"."+itoa(p.Index)+" "+p.ID] = r.Session
		m.Agents[r.Session] = Agent{Session: r.Session, Host: r.Host, TmuxSess: p.Session, Window: p.Window, WindowName: p.WindowName,
			Pane: p.Index, PaneID: p.ID, Cwd: r.Cwd, Branch: r.Branch, Name: name(p, r), Title: r.Title, State: r.State,
			Model: r.Model, Parked: p.Parked, Seen: now.Truncate(time.Minute).UnixMilli()}
		if p.Layout != "" {
			m.Layouts[k] = p.Layout
		}
		m.Slots[k] = slots(panes, p.Session, p.Window)
	}
	used := map[string]bool{}
	for id, a := range m.Agents {
		at := WindowKey(a.TmuxSess, a.Window) + "." + itoa(a.Pane) + " " + a.PaneID // the same pane, not a new server's pane in its place
		quit, ended := exited[id]
		if now.Sub(time.UnixMilli(a.Seen)) > Keep || (held[at] != "" && held[at] != id) || (ended && !live[id] && quit >= a.Seen) {
			delete(m.Agents, id)
			continue
		}
		used[WindowKey(a.TmuxSess, a.Window)] = true
	}
	for k := range m.Layouts {
		if !used[k] {
			delete(m.Layouts, k)
		}
	}
	for k := range m.Slots {
		if !used[k] {
			delete(m.Slots, k)
		}
	}
}

// name is what the sidebar calls a session: its pane's tag, its tmux-bridge name, or its address.
func name(p tmux.Pane, r record.Record) string {
	for _, n := range []string{p.Tag, p.Name, r.Address} {
		if n != "" {
			return n
		}
	}
	return ""
}

// slots is every pane of one window, in index order.
func slots(panes map[string]tmux.Pane, sess string, window int) []Slot {
	var out []Slot
	for _, p := range panes {
		if p.Session == sess && p.Window == window {
			s := Slot{Index: p.Index, ID: p.ID, Cwd: p.Cwd, Sidebar: p.Sidebar}
			if p.Sidebar {
				s.Command = p.Start
			}
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// Exited reads dir (exited/ beside the memory file): one empty file per session the person ended on
// purpose (/exit, /clear, /resume, logout), named by its id, written by the mod at session end; a
// crash or a killed server writes none. Session id → when it ended, epoch ms. Files older than Keep
// are removed.
func Exited(dir string, now time.Time) map[string]int64 {
	out := map[string]int64{}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		info, err := e.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > Keep {
			os.Remove(filepath.Join(dir, e.Name()))
			continue
		}
		out[e.Name()] = info.ModTime().UnixMilli()
	}
	return out
}

// Remembered is every entry with no live session, ordered by tmux session, window and pane, then
// newest first: a total order, so the list holds still from one snapshot to the next.
func Remembered(m Memory, recs []record.Record) []Agent {
	live := map[string]bool{}
	for _, r := range recs {
		live[r.Session] = true
	}
	var out []Agent
	for id, a := range m.Agents {
		if !live[id] {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.TmuxSess != b.TmuxSess {
			return a.TmuxSess < b.TmuxSess
		}
		if a.Window != b.Window {
			return a.Window < b.Window
		}
		if a.Pane != b.Pane {
			return a.Pane < b.Pane
		}
		if a.Seen != b.Seen {
			return a.Seen > b.Seen
		}
		return a.Session < b.Session
	})
	return out
}

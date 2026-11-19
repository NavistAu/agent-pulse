// Package memory keeps what was running where, so a tmux server lost to a crash or a reboot can be
// rebuilt: each Claude session's tmux session, window and pane, its folder and last state, and each
// window's layout. The sidebars write it as records arrive; it outlives the records' 15 s TTL.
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

// Agent is one Claude session as last seen in its pane.
type Agent struct {
	Session    string `json:"session"` // Claude session id, for claude --resume
	TmuxSess   string `json:"tmuxSession"`
	Window     int    `json:"window"`
	WindowName string `json:"windowName"`
	Pane       int    `json:"pane"` // pane index in its window
	PaneID     string `json:"paneId"`
	Cwd        string `json:"cwd"`
	Title      string `json:"title"`
	State      string `json:"state"`
	Model      string `json:"model"`
	Parked     bool   `json:"parked"`
	Seen       int64  `json:"seen"` // epoch ms, to the minute
}

// Memory is the whole file. Layouts are tmux window_layout strings by WindowKey.
type Memory struct {
	Agents  map[string]Agent  `json:"agents"`
	Layouts map[string]string `json:"layouts"`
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

// Note records every live session that sits in a known pane, with its window's layout, and drops
// entries past Keep and entries whose pane another live session now holds.
func Note(m Memory, recs []record.Record, panes map[string]tmux.Pane, now time.Time) {
	held := map[string]string{} // "tmux session:window.pane pane-id" → the live Claude session there (/clear, a new claude)
	for _, r := range recs {
		if r.Tmux == nil {
			continue
		}
		p, ok := panes[r.Tmux.Pane]
		if !ok {
			continue
		}
		held[WindowKey(p.Session, p.Window)+"."+itoa(p.Index)+" "+p.ID] = r.Session
		m.Agents[r.Session] = Agent{Session: r.Session, TmuxSess: p.Session, Window: p.Window, WindowName: p.WindowName,
			Pane: p.Index, PaneID: p.ID, Cwd: r.Cwd, Title: r.Title, State: r.State, Model: r.Model, Parked: p.Parked,
			Seen: now.Truncate(time.Minute).UnixMilli()}
		if p.Layout != "" {
			m.Layouts[WindowKey(p.Session, p.Window)] = p.Layout
		}
	}
	used := map[string]bool{}
	for id, a := range m.Agents {
		at := WindowKey(a.TmuxSess, a.Window) + "." + itoa(a.Pane) + " " + a.PaneID // the same pane, not a new server's pane in its place
		if now.Sub(time.UnixMilli(a.Seen)) > Keep || (held[at] != "" && held[at] != id) {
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
}

// Remembered is every entry with no live session, ordered by tmux session, window and pane; those
// whose tmux session exists again (a new session named like the old one) come first.
func Remembered(m Memory, recs []record.Record, panes map[string]tmux.Pane) []Agent {
	live := map[string]bool{}
	for _, r := range recs {
		live[r.Session] = true
	}
	open := map[string]bool{}
	for _, p := range panes {
		open[p.Session] = true
	}
	var out []Agent
	for id, a := range m.Agents {
		if !live[id] {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if open[a.TmuxSess] != open[b.TmuxSess] {
			return open[a.TmuxSess]
		}
		if a.TmuxSess != b.TmuxSess {
			return a.TmuxSess < b.TmuxSess
		}
		if a.Window != b.Window {
			return a.Window < b.Window
		}
		return a.Pane < b.Pane
	})
	return out
}

package tmux

import (
	"fmt"
	"strings"
)

// Rebuild is one window to bring back: where it was, its layout, and its panes in index order.
type Rebuild struct {
	Session, WindowName string
	Window              int
	Layout              string // tmux window_layout; applied only to a window made whole here
	Panes               []RebuildPane
}

// RebuildPane is one pane: a Claude agent to resume, the pulse sidebar, or (no Command) a shell.
type RebuildPane struct {
	Cwd, Command string
	Sidebar      bool
}

func (p RebuildPane) agent() bool { return p.Command != "" && !p.Sidebar }

// runner is how Resume talks to tmux; a test swaps it.
var runner = run

// Resume brings a window back. Its tmux session is made if missing; the window is made at its old
// index (or the next free one) with every pane, or, if a window of that index and name is still
// there, only its agents are split into it. Each new pane runs its command in its folder through
// the pane's shell, so the shell stays when the command ends. Returns the new pane ids.
func Resume(socket string, w Rebuild) ([]string, error) {
	if len(w.Panes) == 0 {
		return nil, nil
	}
	tmuxCmd := func(args ...string) (string, error) {
		out, err := runner(socket, args...)
		return strings.TrimSpace(out), err
	}
	first, fresh := "", true
	if _, err := tmuxCmd("has-session", "-t", "="+w.Session); err != nil {
		id, err := tmuxCmd("new-session", "-d", "-s", w.Session, "-n", w.WindowName, "-c", w.Panes[0].Cwd, "-P", "-F", "#{pane_id}")
		if err != nil {
			return nil, fmt.Errorf("new session %s: %w", w.Session, err)
		}
		first = id
	} else {
		out, _ := tmuxCmd("list-windows", "-t", "="+w.Session, "-F", "#{window_index}\t#{window_name}\t#{pane_id}")
		taken := false
		for _, line := range strings.Split(out, "\n") {
			f := strings.Split(line, "\t")
			if len(f) == 3 && f[0] == fmt.Sprint(w.Window) {
				taken = true
				if f[1] == w.WindowName {
					first, fresh = f[2], false
				}
			}
		}
		if first == "" {
			target := fmt.Sprintf("=%s:%d", w.Session, w.Window)
			if taken {
				target = "=" + w.Session + ":"
			}
			id, err := tmuxCmd("new-window", "-d", "-t", target, "-n", w.WindowName, "-c", w.Panes[0].Cwd, "-P", "-F", "#{pane_id}")
			if err != nil {
				return nil, fmt.Errorf("new window %s: %w", w.WindowName, err)
			}
			first = id
		}
	}
	var ids []string
	var made []RebuildPane // the pane each id runs
	rest := w.Panes
	if fresh {
		ids, made, rest = []string{first}, []RebuildPane{w.Panes[0]}, w.Panes[1:]
	}
	for _, p := range rest {
		if !fresh && !p.agent() { // the window is still there with its own shells and sidebar
			continue
		}
		// split the newest pane: tmux numbers a split right after its target, so panes keep their order
		at := first
		if len(ids) > 0 {
			at = ids[len(ids)-1]
		}
		id, err := tmuxCmd("split-window", "-d", "-t", at, "-c", p.Cwd, "-P", "-F", "#{pane_id}")
		if err != nil {
			return ids, fmt.Errorf("split for %s: %w", p.Cwd, err)
		}
		ids, made = append(ids, id), append(made, p)
		if fresh {
			_, _ = tmuxCmd("select-layout", "-t", first, "tiled") // room for the next split
		}
	}
	if fresh && w.Layout != "" {
		_, _ = tmuxCmd("select-layout", "-t", first, w.Layout) // a layout for another pane count fails: keep tmux's
	}
	for i, id := range ids {
		p := made[i]
		if p.Sidebar {
			_, _ = tmuxCmd("set-option", "-p", "-t", id, "@pulse_sidebar", "1")
		}
		if p.Command == "" {
			continue
		}
		if _, err := tmuxCmd("send-keys", "-t", id, "-l", p.Command); err != nil {
			return ids, err
		}
		if _, err := tmuxCmd("send-keys", "-t", id, "Enter"); err != nil {
			return ids, err
		}
	}
	return ids, nil
}

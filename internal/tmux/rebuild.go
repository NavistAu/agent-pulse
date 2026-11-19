package tmux

import (
	"fmt"
	"strings"
)

// Rebuild is one window to bring back: where it was, its layout, and a command per pane.
type Rebuild struct {
	Session, WindowName string
	Window              int
	Layout              string // tmux window_layout; applied only to a window made whole here
	Panes               []RebuildPane
}

type RebuildPane struct{ Cwd, Command string }

// runner is how Resume talks to tmux; a test swaps it.
var runner = run

// Resume brings a window back. Its tmux session is made if missing; the window is made at its old
// index (or the next free one), or, if a window of that index and name is still there, its panes
// are split into it. Each new pane runs its command in its folder through the pane's shell, so the
// shell stays when the command ends. Returns the new pane ids.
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
	rest := w.Panes
	if fresh {
		ids, rest = []string{first}, w.Panes[1:]
	}
	for _, p := range rest {
		id, err := tmuxCmd("split-window", "-d", "-t", first, "-c", p.Cwd, "-P", "-F", "#{pane_id}")
		if err != nil {
			return ids, fmt.Errorf("split for %s: %w", p.Cwd, err)
		}
		ids = append(ids, id)
	}
	if fresh && w.Layout != "" {
		_, _ = tmuxCmd("select-layout", "-t", first, w.Layout) // a layout for another pane count fails: keep tmux's
	}
	for i, id := range ids {
		c := w.Panes[len(w.Panes)-len(ids)+i].Command
		if _, err := tmuxCmd("send-keys", "-t", id, "-l", c); err != nil {
			return ids, err
		}
		if _, err := tmuxCmd("send-keys", "-t", id, "Enter"); err != nil {
			return ids, err
		}
	}
	return ids, nil
}

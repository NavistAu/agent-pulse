package tmux

import (
	"fmt"
	"os/exec"
	"strings"
)

// Window is a window on the server and the pane ids that carry the pulse sidebar.
type Window struct {
	ID       string // @N
	Index    int
	Sidebars []string
	Active   bool // the client's current window
}

func run(socket string, args ...string) (string, error) {
	out, err := exec.Command("tmux", append([]string{"-S", socket}, args...)...).Output()
	return string(out), err
}

// Windows lists every window and its sidebar panes (panes whose @pulse_sidebar is set).
func Windows(socket string) ([]Window, error) {
	out, err := run(socket, "list-panes", "-a", "-F", "#{window_id}\t#{window_index}\t#{pane_id}\t#{@pulse_sidebar}\t#{window_active}#{session_attached}")
	if err != nil {
		return nil, err
	}
	return parseWindows(out), nil
}

func parseWindows(out string) []Window {
	var ws []Window
	at := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 5 {
			continue
		}
		i, ok := at[f[0]]
		if !ok {
			var idx int
			fmt.Sscan(f[1], &idx)
			ws = append(ws, Window{ID: f[0], Index: idx})
			i = len(ws) - 1
			at[f[0]] = i
		}
		if f[3] == "1" {
			ws[i].Sidebars = append(ws[i].Sidebars, f[2])
		}
		if strings.HasPrefix(f[4], "1") && f[4] != "10" {
			ws[i].Active = true
		}
	}
	return ws
}

// SetColours gives every window its pulse colours as window options, for the tab formats:
// @pulse_colour (full strength, for marks) and @pulse_colour_text (the readable shade).
func SetColours(socket string, colour func(index int) (bar, text string)) error {
	ws, err := Windows(socket)
	if err != nil {
		return err
	}
	var args []string
	for _, w := range ws {
		bar, text := colour(w.Index)
		args = append(args, "set-option", "-w", "-t", w.ID, "@pulse_colour", bar, ";",
			"set-option", "-w", "-t", w.ID, "@pulse_colour_text", text, ";")
	}
	if len(args) == 0 {
		return nil
	}
	_, err = run(socket, args[:len(args)-1]...)
	return err
}

// ToggleSidebar opens the sidebar down the left of a window at width columns, or closes it if it
// is open. all does every window: opens where missing, or closes all if every window has one.
func ToggleSidebar(socket, command string, width int, all bool) error {
	ws, err := Windows(socket)
	if err != nil {
		return err
	}
	var targets []Window
	for _, w := range ws {
		if all || w.Active {
			targets = append(targets, w)
		}
	}
	open := false // any target without one: open; otherwise close
	for _, w := range targets {
		if len(w.Sidebars) == 0 {
			open = true
		}
	}
	for _, w := range targets {
		switch {
		case open && len(w.Sidebars) == 0:
			id, err := run(socket, "split-window", "-hbfd", "-l", fmt.Sprint(width), "-t", w.ID, "-P", "-F", "#{pane_id}", command)
			if err != nil {
				return err
			}
			if _, err := run(socket, "set-option", "-p", "-t", strings.TrimSpace(id), "@pulse_sidebar", "1"); err != nil {
				return err
			}
		case !open:
			for _, p := range w.Sidebars {
				if _, err := run(socket, "kill-pane", "-t", p); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Resize sets a pane's width.
func Resize(socket, pane string, width int) error {
	_, err := run(socket, "resize-pane", "-t", pane, "-x", fmt.Sprint(width))
	return err
}

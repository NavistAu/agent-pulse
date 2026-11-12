// Package tmux names panes and moves the client to one.
package tmux

import (
	"os/exec"
	"strconv"
	"strings"
)

// Pane is one tmux pane. Name is its tmux-bridge name (@tb_name) and Tag its pane tag (@pane_tag),
// empty when unset. Active is true for the active pane of its window; WindowActive for the active
// window of its session.
type Pane struct {
	ID, Session, WindowName, Name, Tag string
	Window, Index                      int
	Active, WindowActive               bool
}

const format = "#{pane_id}\t#{session_name}\t#{window_index}\t#{window_name}\t#{pane_index}\t#{pane_active}\t#{window_active}\t#{@tb_name}\t#{@pane_tag}"

func parsePanes(out string) map[string]Pane {
	panes := map[string]Pane{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 9 {
			continue
		}
		w, _ := strconv.Atoi(f[2])
		i, _ := strconv.Atoi(f[4])
		panes[f[0]] = Pane{ID: f[0], Session: f[1], Window: w, WindowName: f[3], Index: i,
			Active: f[5] == "1", WindowActive: f[6] == "1", Name: f[7], Tag: f[8]}
	}
	return panes
}

// Panes is every pane on the server at socket, by pane id.
func Panes(socket string) (map[string]Pane, error) {
	out, err := exec.Command("tmux", "-S", socket, "list-panes", "-a", "-F", format).Output()
	if err != nil {
		return nil, err
	}
	return parsePanes(string(out)), nil
}

// Jump makes pane the current pane of this client, switching session and window as needed.
func Jump(socket, pane string) error {
	return exec.Command("tmux", "-S", socket,
		"switch-client", "-t", pane, ";", "select-window", "-t", pane, ";", "select-pane", "-t", pane).Run()
}

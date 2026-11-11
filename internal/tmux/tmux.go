// Package tmux names panes and moves the client to one.
package tmux

import (
	"os/exec"
	"strconv"
	"strings"
)

type Pane struct {
	ID, Session, WindowName string
	Window                  int
}

const format = "#{pane_id}\t#{session_name}\t#{window_index}\t#{window_name}"

func parsePanes(out string) map[string]Pane {
	panes := map[string]Pane{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 {
			continue
		}
		w, _ := strconv.Atoi(f[2])
		panes[f[0]] = Pane{ID: f[0], Session: f[1], Window: w, WindowName: f[3]}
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

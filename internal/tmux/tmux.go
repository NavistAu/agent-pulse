// Package tmux names panes and moves the client to one.
package tmux

import (
	"os/exec"
	"strconv"
	"strings"
)

// Name is the pane's tmux-bridge name (@tb_name), empty when it has none.
type Pane struct {
	ID, Session, WindowName, Name string
	Window                        int
}

const format = "#{pane_id}\t#{session_name}\t#{window_index}\t#{window_name}\t#{@tb_name}"

func parsePanes(out string) map[string]Pane {
	panes := map[string]Pane{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 5)
		if len(f) < 4 {
			continue
		}
		w, _ := strconv.Atoi(f[2])
		p := Pane{ID: f[0], Session: f[1], Window: w, WindowName: f[3]}
		if len(f) == 5 {
			p.Name = f[4]
		}
		panes[f[0]] = p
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

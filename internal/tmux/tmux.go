// Package tmux names panes and moves the client to one.
package tmux

import (
	"os/exec"
	"strconv"
	"strings"
)

// Pane is one tmux pane. Name is its tmux-bridge name (@tb_name) and Tag its pane tag (@pane_tag),
// empty when unset. Active is true for the active pane of its window; WindowActive for the active
// window of its session. Parked is set when the person marked it idle on purpose (@pulse_idle),
// Collapsed when they folded it to its title bar (@precollapse_h).
type Pane struct {
	ID, Session, WindowName, Name, Tag string
	Window, Index                      int
	Active, WindowActive               bool
	Parked, Collapsed                  bool
	Layout                             string // its window's window_layout, to rebuild it
	Cwd, Start                         string // its folder and the command it was started with
	Sidebar                            bool   // it carries the pulse sidebar (@pulse_sidebar)
}

const format = "#{pane_id}\t#{session_name}\t#{window_index}\t#{window_name}\t#{pane_index}\t#{pane_active}\t#{window_active}\t#{@tb_name}\t#{@pane_tag}\t#{@pulse_idle}\t#{@precollapse_h}\t#{window_layout}\t#{pane_current_path}\t#{pane_start_command}\t#{@pulse_sidebar}"

func parsePanes(out string) map[string]Pane {
	panes := map[string]Pane{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 9 {
			continue
		}
		f = append(f, "", "", "", "", "", "") // a format older than the last fields
		w, _ := strconv.Atoi(f[2])
		i, _ := strconv.Atoi(f[4])
		panes[f[0]] = Pane{ID: f[0], Session: f[1], Window: w, WindowName: f[3], Index: i,
			Active: f[5] == "1", WindowActive: f[6] == "1", Name: f[7], Tag: f[8], Parked: f[9] == "1", Collapsed: f[10] != "",
			Layout: f[11], Cwd: f[12], Start: f[13], Sidebar: f[14] == "1"}
	}
	return panes
}

// TogglePark parks the pane (pulse treats its agent as idle on purpose), or unparks it.
func TogglePark(socket, pane string) error {
	out, err := exec.Command("tmux", "-S", socket, "display-message", "-p", "-t", pane, "#{@pulse_idle}").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) == "1" {
		return exec.Command("tmux", "-S", socket, "set-option", "-p", "-u", "-t", pane, "@pulse_idle").Run()
	}
	return exec.Command("tmux", "-S", socket, "set-option", "-p", "-t", pane, "@pulse_idle", "1").Run()
}

// Respawn replaces pane's process with a fresh shell in cwd and types command into it, as Resume does.
// It ends whatever ran there: the caller keeps a way back (a Claude session stays resumable).
func Respawn(socket, pane, cwd, command string) error {
	if err := exec.Command("tmux", "-S", socket, "respawn-pane", "-k", "-t", pane, "-c", cwd).Run(); err != nil {
		return err
	}
	if err := exec.Command("tmux", "-S", socket, "send-keys", "-t", pane, "-l", command).Run(); err != nil {
		return err
	}
	return exec.Command("tmux", "-S", socket, "send-keys", "-t", pane, "Enter").Run()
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

// Package awake keeps a closed-lid laptop working on battery while agents run, and puts it to
// sleep at low battery or once nothing has worked for a while. macOS sleeps a closed lid on battery
// whatever caffeinate asks; only `pmset -b disablesleep 1` stops it, and that needs root, through a
// sudoers rule the person adds once (README). Off by default; only `pulse awake on` turns it on.
package awake

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	LowBattery = 20               // percent: at or below, on battery, sleep
	IdleFor    = 30 * time.Minute // no session working this long: sleep
	Every      = time.Minute
)

// StatePath marks awake on while it exists; it holds the watcher's pid.
func StatePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "pulse", "awake")
}

// On reports whether awake is on (the sidebar headline shows it, so it is never forgotten).
func On() bool {
	_, err := os.Stat(StatePath())
	return err == nil
}

// Battery is `pmset -g batt` read: the percent, and whether the machine runs on it.
type Battery struct {
	Percent   int
	OnBattery bool
}

var pctRe = regexp.MustCompile(`(\d+)%`)

func ParseBattery(out string) (Battery, bool) {
	m := pctRe.FindStringSubmatch(out)
	if m == nil {
		return Battery{}, false
	}
	p, _ := strconv.Atoi(m[1])
	return Battery{Percent: p, OnBattery: strings.Contains(out, "'Battery Power'")}, true
}

// Sleep decides, each minute while on, whether to give up and sleep: low battery while on it, or
// nothing has worked for IdleFor. On AC only the idle rule applies.
func Sleep(b Battery, idle time.Duration) (bool, string) {
	switch {
	case b.OnBattery && b.Percent <= LowBattery:
		return true, fmt.Sprintf("battery at %d%%", b.Percent)
	case idle >= IdleFor:
		return true, "nothing has worked for " + idle.Round(time.Minute).String()
	}
	return false, ""
}

func pmset(args ...string) error {
	out, err := exec.Command("sudo", append([]string{"-n", "/usr/bin/pmset"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("sudo -n pmset %s: %v %s (the sudoers rule in the README is missing?)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Enable disables battery sleep, writes the state file and starts the watcher, detached.
func Enable(self string) error {
	if err := pmset("-b", "disablesleep", "1"); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(StatePath()), 0o755); err != nil {
		return err
	}
	cmd := exec.Command(self, "awake", "watch")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = pmset("-b", "disablesleep", "0")
		return err
	}
	pid := cmd.Process.Pid // Release sets it to -1
	_ = cmd.Process.Release()
	return os.WriteFile(StatePath(), []byte(strconv.Itoa(pid)), 0o644)
}

// Disable restores battery sleep and removes the state file; the watcher sees it gone and exits.
func Disable() error {
	os.Remove(StatePath())
	return pmset("-b", "disablesleep", "0")
}

// Watch runs until the state file goes. busy says whether any session works now. When Sleep says
// so it turns awake off and puts the machine to sleep.
func Watch(busy func() bool) {
	last := time.Now()
	for range time.Tick(Every) {
		if !On() {
			return
		}
		if busy() {
			last = time.Now()
		}
		out, _ := exec.Command("pmset", "-g", "batt").Output()
		b, ok := ParseBattery(string(out))
		if !ok {
			continue
		}
		if sleep, _ := Sleep(b, time.Since(last)); sleep {
			_ = Disable()
			_ = exec.Command("pmset", "sleepnow").Run()
			return
		}
	}
}

// Status is one line: on or off, the battery, and whether macOS has battery sleep disabled.
func Status() string {
	state := "off"
	if On() {
		state = "on"
	}
	out, _ := exec.Command("pmset", "-g", "batt").Output()
	b, _ := ParseBattery(string(out))
	src := "AC"
	if b.OnBattery {
		src = "battery"
	}
	g, _ := exec.Command("pmset", "-g").Output()
	disabled := regexp.MustCompile(`SleepDisabled\s+1`).Match(g)
	return fmt.Sprintf("awake %s · %d%% on %s · sleep disabled: %v", state, b.Percent, src, disabled)
}

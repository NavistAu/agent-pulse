package tmux

import (
	"errors"
	"strings"
	"testing"
)

type fake struct {
	calls   []string
	reply   map[string]string // by first word
	missing bool              // has-session fails
	n       int
}

func (f *fake) run(_ string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "has-session":
		if f.missing {
			return "", errors.New("no session")
		}
	case "new-session", "new-window", "split-window":
		f.n++
		return "%" + string(rune('0'+f.n)) + "\n", nil
	}
	return f.reply[args[0]], nil
}

func with(t *testing.T, f *fake) {
	old := runner
	runner = f.run
	t.Cleanup(func() { runner = old })
}

func two() Rebuild {
	return Rebuild{Session: "work", WindowName: "pulse", Window: 2, Layout: "abcd,80x24,0,0",
		Panes: []RebuildPane{
			{Cwd: "/s", Command: "pulse tui --sidebar 44", Sidebar: true},
			{Cwd: "/a", Command: "claude --resume s1"},
			{Cwd: "/sh"},
			{Cwd: "/b", Command: "claude --resume s2"}}}
}

func TestResumeMakesTheSessionAndWindowWhole(t *testing.T) {
	f := &fake{missing: true}
	with(t, f)
	ids, err := Resume("sock", two())
	if err != nil || strings.Join(ids, " ") != "%1 %2 %3 %4" {
		t.Fatalf("%v %v", ids, err)
	}
	want := []string{
		"has-session -t =work",
		"new-session -d -s work -n pulse -c /s -P -F #{pane_id}",
		"split-window -d -t %1 -c /a -P -F #{pane_id}", "select-layout -t %1 tiled",
		"split-window -d -t %2 -c /sh -P -F #{pane_id}", "select-layout -t %1 tiled",
		"split-window -d -t %3 -c /b -P -F #{pane_id}", "select-layout -t %1 tiled",
		"select-layout -t %1 abcd,80x24,0,0",
		"set-option -p -t %1 @pulse_sidebar 1",
		"send-keys -t %1 -l pulse tui --sidebar 44", "send-keys -t %1 Enter",
		"send-keys -t %2 -l claude --resume s1", "send-keys -t %2 Enter",
		"send-keys -t %4 -l claude --resume s2", "send-keys -t %4 Enter",
	}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(f.calls, "\n"))
	}
}

func TestResumeSplitsIntoTheWindowStillThere(t *testing.T) {
	f := &fake{reply: map[string]string{"list-windows": "1\tshell\t%7\n2\tpulse\t%8\n"}}
	with(t, f)
	ids, _ := Resume("sock", two())
	calls := strings.Join(f.calls, "\n")
	if strings.Join(ids, " ") != "%1 %2" || !strings.Contains(calls, "split-window -d -t %8 -c /a") ||
		!strings.Contains(calls, "split-window -d -t %1 -c /b") || strings.Contains(calls, "-c /s ") ||
		strings.Contains(calls, "-c /sh") || strings.Contains(calls, "select-layout") {
		t.Fatalf("%v\n%s", ids, strings.Join(f.calls, "\n"))
	}
}

func TestResumeTakesTheNextIndexWhenItsOwnIsTaken(t *testing.T) {
	f := &fake{reply: map[string]string{"list-windows": "2\tmail\t%7\n"}}
	with(t, f)
	_, _ = Resume("sock", two())
	if !strings.Contains(strings.Join(f.calls, "\n"), "new-window -d -t =work: -n pulse -c /s") {
		t.Fatal(strings.Join(f.calls, "\n"))
	}
}

package tui

import (
	"math"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"pulse/internal/record"
	"pulse/internal/tmux"
)

var t0 = time.UnixMilli(1_794_000_000_000)

func ago(d time.Duration) int64 { return t0.Add(-d).UnixMilli() }

func fixture() []Row {
	panes := map[string]tmux.Pane{
		"%20": {ID: "%20", Session: "main", Window: 2, WindowName: "pulse test"},
		"%3":  {ID: "%3", Session: "alpha", Window: 1, WindowName: "edit"},
	}
	recs := []record.Record{
		{Session: "s1", Cwd: "/x/scratchpad", Branch: "main", State: "blocked", Main: true, CacheTTL: 300000,
			LastRequest: ago(time.Minute), Seq: 5, Tmux: &record.Tmux{Pane: "%20"},
			Fg:         map[string]record.Fg{"t1": {Tool: "Bash", Command: "ping -c 30 127.0.0.1", StartedAt: ago(4 * time.Minute)}},
			Background: []record.Bg{{Type: "shell", Description: "sleep 40", FirstSeen: ago(2 * time.Minute)}},
			Crons:      []record.Cron{{Schedule: "*/5 * * * *"}},
			Blocked:    map[string]record.Cause{"t1": {Reason: "permission: Bash", At: ago(12 * time.Second)}}},
		{Session: "s2", Cwd: "/y/app", State: "awaiting", Seq: 9, Tmux: &record.Tmux{Pane: "%3"}},
		{Session: "s3", Cwd: "/z/gone", State: "awaiting", Seq: 1, Tmux: &record.Tmux{Pane: "%99"}},
	}
	return Rows(recs, panes)
}

func TestRowsGroupAndSort(t *testing.T) {
	rows := fixture()
	if rows[0].Pane.Session != "alpha" || rows[1].Pane.Session != "main" || rows[2].Pane.Session != "" {
		t.Fatalf("order: %+v", rows)
	}
}

func TestRenderTableAndInspector(t *testing.T) {
	seen := map[string]Seen{"s1": {Seq: 5, At: t0}, "s2": {Seq: 9, At: t0}, "s3": {Seq: 1, At: t0.Add(-20 * time.Second)}}
	rows := fixture()
	items := tree(rows, map[string]bool{}, map[string]int{"s:s1": 0}, t0)
	sel := -1
	for i, it := range items {
		if it.key == "s:s1" {
			sel = i
		}
	}
	out := ansi.Strip(Render(View{Items: items, Sel: sel, Seen: seen, Now: t0, W: 140, H: 40, Status: "comb live", AllRows: rows}))
	for _, want := range []string{
		"pulse", "comb live", "sessions 3",
		"alpha", "1 edit", "main", "2 pulse test", "elsewhere",
		"scratchpad", "blocked", "stale",
		"waiting on you", "permission: Bash",
		"foreground", "ping -c 30 127.0.0.1", "4m00",
		"background", "sleep 40",
		"wakeups", "*/5 * * * *",
		"cache ▰▰▰▰▱", "last call 1m00 ago",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "▌") != 1 {
		t.Errorf("one cursor expected:\n%s", out)
	}
	if n := strings.Count(out, "\n") + 1; n != 40 {
		t.Errorf("%d lines, want 40", n)
	}
}

// The screen's shape holds still while sessions churn: same line count, same width, every frame.
func TestDemoKeepsTheLayoutFixed(t *testing.T) {
	for _, size := range [][2]int{{160, 40}, {90, 30}} {
		m := newModel("demo")
		m.demo = NewSim(t0)
		m.w, m.h = size[0], size[1]
		for s := range 1500 { // five simulated minutes
			m.Update(tickMsg(t0.Add(time.Duration(s) * spin)))
			if s%50 == 0 {
				m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
				m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
			}
			out := m.View().Content
			lines := strings.Split(out, "\n")
			if len(lines) != size[1] {
				t.Fatalf("%v step %d: %d lines", size, s, len(lines))
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w != size[0] {
					t.Fatalf("%v step %d line %d: width %d\n%s", size, s, i, w, ansi.Strip(out))
				}
			}
		}
	}
}

func TestDur(t *testing.T) {
	for d, want := range map[time.Duration]string{12 * time.Second: "12s", 2*time.Minute + 5*time.Second: "2m05", 12 * time.Minute: "12m", 65 * time.Minute: "1h05"} {
		if got := dur(d); got != want {
			t.Errorf("%v: got %q want %q", d, got, want)
		}
	}
}

func luminance(hex string) float64 {
	var c [3]float64
	for i := range c {
		var v int
		for _, ch := range hex[1+2*i : 3+2*i] {
			v = v*16 + strings.IndexRune("0123456789abcdef", ch)
		}
		s := float64(v) / 255
		if s <= 0.04045 {
			c[i] = s / 12.92
		} else {
			c[i] = math.Pow((s+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

func TestColoursMeetAAA(t *testing.T) {
	bg := luminance(Background)
	for _, fg := range []string{Red, Amber, Green, Dim} {
		if r := (luminance(fg) + 0.05) / (bg + 0.05); r < 7 {
			t.Errorf("%s on %s: %.2f:1", fg, Background, r)
		}
	}
}

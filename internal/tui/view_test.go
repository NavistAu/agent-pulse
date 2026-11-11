package tui

import (
	"math"
	"strings"
	"testing"
	"time"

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

func TestRenderTree(t *testing.T) {
	seen := map[string]Seen{"s1": {Seq: 5, At: t0}, "s2": {Seq: 9, At: t0}, "s3": {Seq: 1, At: t0.Add(-20 * time.Second)}}
	out := ansi.Strip(Render(fixture(), seen, t0, 1, 100))
	for _, want := range []string{
		"pulse · 3 sessions",
		"alpha", "  1 edit", "main", "  2 pulse test", "(unknown pane)",
		"▌ %20  scratchpad (main)", "blocked", "cache 1m / 5m",
		"main    thinking",
		"Bash    ping -c 30 127.0.0.1", "4m",
		"bg      shell · sleep 40", "2m",
		"cron    */5 * * * *",
		"!       permission: Bash", "12s",
		"stale",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "▌") != 1 {
		t.Errorf("one cursor expected:\n%s", out)
	}
}

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{12 * time.Second: "12s", 2*time.Minute + 5*time.Second: "2m", 65 * time.Minute: "1h05m"} {
		if got := duration(d); got != want {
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

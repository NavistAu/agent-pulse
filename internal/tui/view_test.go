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

func row(state string, f func(*record.Record)) Row {
	r := record.Record{Session: "s", State: state, Since: ago(time.Minute), Seq: 1, CacheTTL: 300_000,
		LastRequest: ago(time.Minute), Tmux: &record.Tmux{Pane: "%1"}}
	if f != nil {
		f(&r)
	}
	return Row{Rec: r, Pane: tmux.Pane{ID: "%1", Session: "0", Window: 1, WindowName: "w", Index: 0}}
}

func word(r Row) string { return Classify(r, map[string]Seen{"s": {Seq: 1, At: t0}}, t0).Word }

func TestClassify(t *testing.T) {
	cases := []struct {
		want string
		r    Row
	}{
		{"asks", row("blocked", func(r *record.Record) { r.Blocked = map[string]record.Cause{"x": {Reason: "permission: Bash"}} })},
		{"fail", row("failed", nil)},
		{"done", row("awaiting", nil)},
		{"idle", row("awaiting", func(r *record.Record) { r.LastRequest = ago(6 * time.Minute) })},
		{"think", row("working", func(r *record.Record) { r.Main = true })},
		{"tools", row("working", func(r *record.Record) { r.Fg = map[string]record.Fg{"c": {Tool: "Bash", StartedAt: ago(time.Minute)}} })},
		{"stuck", row("working", func(r *record.Record) {
			r.Fg = map[string]record.Fg{"c": {Tool: "Bash", StartedAt: ago(5 * time.Minute)}}
		})},
		{"cmpct", row("working", func(r *record.Record) { r.Compacting = ago(time.Second) })},
		{"subs", row("background", func(r *record.Record) { r.Subagents = map[string]record.Sub{"a": {Type: "Explore"}} })},
		{"waits", row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}} })},
		{"peer", row("waiting", nil)},
		{"miss", row("background", func(r *record.Record) { r.Subagents = map[string]record.Sub{"a": {}}; r.LastRequest = ago(time.Hour) })},
		{"miss", row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}}; r.LastRequest = ago(time.Hour) })},
		// a wakeup due before the cache expires is a safe loop; one after it is a wait
		{"loop", row("sleeping", func(r *record.Record) { r.LastRequest = ago(0); r.Crons = []record.Cron{{Schedule: "* * * * *"}} })},
		{"waits", row("sleeping", func(r *record.Record) { r.Crons = []record.Cron{{Schedule: "0 0 1 1 *"}} })},
	}
	for _, c := range cases {
		if got := word(c.r); got != c.want {
			t.Errorf("%s: got %q want %q", c.r.Rec.State, got, c.want)
		}
	}
	stale := Classify(row("working", nil), map[string]Seen{"s": {Seq: 1, At: t0.Add(-20 * time.Second)}}, t0)
	if stale.Word != "lost" || !stale.Needs {
		t.Errorf("stale: %+v", stale)
	}
	// an unbounded wait grows into needing a look
	old := row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}}; r.Since = ago(20 * time.Minute) })
	if !Classify(old, nil, t0).Needs {
		t.Error("an old wait should need a look")
	}
}

func TestListLaysOutWindowsAgentsAndCounts(t *testing.T) {
	Layout = 0
	defer func() { Layout = 1 }()
	a := row("blocked", func(r *record.Record) {
		r.Session = "a"
		r.Blocked = map[string]record.Cause{"x": {Reason: "permission: Bash"}}
		r.Context = &record.Context{Tokens: 230_000, Window: 1_000_000}
		r.Subagents = map[string]record.Sub{"1": {Model: "claude-sonnet-5-5"}, "2": {Model: "claude-sonnet-5-5"}, "3": {Model: "fable"}}
		r.Background = []record.Bg{{Type: "shell"}}
	})
	a.Pane.Name, a.Pane.Active, a.Pane.WindowActive = "api", true, true
	b := row("awaiting", func(r *record.Record) { r.Session = "b"; r.Cwd = "/x/web"; r.LastRequest = ago(time.Hour) })
	b.Pane.Window, b.Pane.WindowName = 2, "web"
	seen := map[string]Seen{"a": {Seq: 1, At: t0}, "b": {Seq: 1, At: t0}}
	lines := List([]Row{a, b}, seen, t0, "a", 40)
	var got []string
	for _, l := range lines {
		got = append(got, ansi.Strip(l.Text))
		if w := ansi.StringWidth(l.Text); w != 40 {
			t.Errorf("width %d: %q", w, ansi.Strip(l.Text))
		}
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"▸1 w", "▶ 0 api", "! asks", "23%", "shells    1", "subagents 2 sonnet 1 fable", "2 web", "◇ idle", "cold"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if len(lines) != 8 { // two windows, each a heading and one agent of three lines
		t.Errorf("%d lines\n%s", len(lines), all)
	}
}

func TestRenderFillsTheScreenExactly(t *testing.T) {
	m := newModel("s")
	m.apply(snapMsg{recs: []record.Record{row("working", func(r *record.Record) { r.Main = true }).Rec},
		panes: map[string]tmux.Pane{"%1": {ID: "%1", Session: "0", Window: 1}}, at: t0})
	for _, size := range [][2]int{{30, 16}, {40, 50}, {90, 30}} {
		m.w, m.h = size[0], size[1]
		out := strings.Split(m.Render(), "\n")
		if len(out) != size[1] {
			t.Fatalf("%v: %d lines", size, len(out))
		}
		for _, l := range out {
			if w := ansi.StringWidth(l); w != size[0] {
				t.Fatalf("%v: width %d: %q", size, w, ansi.Strip(l))
			}
		}
	}
}

func TestNewer(t *testing.T) {
	if !newer("2.1.322", "2.1.99") || newer("2.1.99", "2.1.322") || newer("2.1.3", "2.1.3") || !newer("2.1.3", "") {
		t.Fatal("version order")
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

func TestTextColoursMeetAAA(t *testing.T) {
	bg := luminance(Background)
	texts := []string{Red, Amber, Green, Text, Dim, Current, TbName, PaneTag}
	for _, w := range windowColours {
		texts = append(texts, w.Text)
		if r := (luminance(w.Bar) + 0.05) / (luminance(Background) + 0.05); r < 3 {
			t.Errorf("bar %s on %s: %.2f:1", w.Bar, Background, r)
		}
	}
	for _, c := range texts {
		if r := (luminance(c) + 0.05) / (bg + 0.05); r < 7 {
			t.Errorf("%s on %s: %.2f:1", c, Background, r)
		}
	}
}

func TestTextKeepsAAAOnTheContextTint(t *testing.T) {
	for _, bg := range []string{CtxTint, CtxHigh} {
		l := luminance(bg)
		for _, c := range []string{Red, Amber, Green, Text, Dim} {
			if r := (luminance(c) + 0.05) / (l + 0.05); r < 7 {
				t.Errorf("%s on %s: %.2f:1", c, bg, r)
			}
		}
	}
}

func TestASessionSpinsWhileAnyOfItsOwnWorkRuns(t *testing.T) {
	seen := map[string]Seen{"s": {Seq: 1, At: t0}}
	subs := row("background", func(r *record.Record) { r.Subagents = map[string]record.Sub{"a": {}} })
	shell := row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}} })
	done := row("awaiting", nil)
	if Classify(subs, seen, t0).Spin == nil || Classify(shell, seen, t0).Spin == nil || Classify(done, seen, t0).Spin != nil {
		t.Fatal("subagents and shells spin; a finished session does not")
	}
}

func TestEveryLayoutKeepsThreeLinesAtWidth(t *testing.T) {
	defer func() { Layout = 1 }()
	a := row("blocked", func(r *record.Record) {
		r.Blocked = map[string]record.Cause{"x": {Reason: "permission: Bash"}}
		r.Context = &record.Context{Tokens: 400_000, Window: 1_000_000}
		r.Subagents = map[string]record.Sub{"1": {Model: "claude-sonnet-5-5"}}
	})
	for Layout = range Layouts {
		for _, w := range []int{30, 40, 60} {
			lines := List([]Row{a}, map[string]Seen{"s": {Seq: 1, At: t0}}, t0, "s", w)
			if len(lines) != 4 {
				t.Fatalf("%s: %d lines", Layouts[Layout], len(lines))
			}
			for _, l := range lines {
				if got := ansi.StringWidth(l.Text); got != w {
					t.Fatalf("%s at %d: width %d: %q", Layouts[Layout], w, got, ansi.Strip(l.Text))
				}
			}
		}
	}
}

func TestColumnsShowsSubagentModelsAndTypesBesideEqualBars(t *testing.T) {
	Layout = 1
	a := row("background", func(r *record.Record) {
		r.Context = &record.Context{Tokens: 450_000, Window: 1_000_000}
		r.Subagents = map[string]record.Sub{"1": {Type: "Explore", Model: "claude-sonnet-5-5"}, "2": {Type: "Explore", Model: "claude-sonnet-5-5"}, "3": {Type: "Plan", Model: "fable"}}
	})
	lines := List([]Row{a}, map[string]Seen{"s": {Seq: 1, At: t0}}, t0, "", 44)
	two, three := ansi.Strip(lines[2].Text), ansi.Strip(lines[3].Text)
	for _, want := range []string{"⣾ 3", "sonnet 2 fable 1", "45%"} {
		if !strings.Contains(two, want) {
			t.Errorf("line 2 %q lacks %q", two, want)
		}
	}
	if !strings.Contains(three, "Explore 2 Plan 1") {
		t.Errorf("line 3 %q lacks the types", three)
	}
	if ansi.StringWidth(two[:strings.Index(two, "│")]) != ansi.StringWidth(three[:strings.Index(three, "│")]) || strings.Count(two, "━") != 10 || strings.Count(three, "━") != 10 {
		t.Errorf("bars differ:\n%s\n%s", two, three)
	}
}

package tui

import (
	"math"
	"strconv"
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
		{"you", row("person", func(r *record.Record) { r.Waits = "trust .shuhi.sh"; r.Background = []record.Bg{{Type: "shell"}} })},
		{"fail", row("failed", nil)},
		{"done", row("awaiting", nil)},
		{"idle", row("awaiting", func(r *record.Record) { r.LastRequest = ago(6 * time.Minute) })},
		{"think", row("working", func(r *record.Record) { r.Main = true })},
		{"tools", row("working", func(r *record.Record) { r.Fg = map[string]record.Fg{"c": {Tool: "Bash", StartedAt: ago(time.Minute)}} })},
		{"stuck", row("working", func(r *record.Record) {
			r.Fg = map[string]record.Fg{"c": {Tool: "Bash", StartedAt: ago(5 * time.Minute)}}
		})},
		{"cmpct", row("working", func(r *record.Record) { r.Compacting = ago(time.Second) })},
		{"subs", row("background", func(r *record.Record) {
			r.Subagents = map[string]record.Sub{"a": {Type: "Explore", Status: "running", MovedAt: ago(time.Minute)}}
		})},
		// a subagent that has not asked the model anything for an hour is held, hung or forgotten
		{"subs", row("background", func(r *record.Record) {
			r.Subagents = map[string]record.Sub{"a": {Status: "running", StartedAt: ago(time.Hour)}}
		})}, // no reading yet
		{"quiet", row("background", func(r *record.Record) {
			r.Subagents = map[string]record.Sub{"a": {Status: "running", MovedAt: ago(20 * time.Minute)}}
		})},
		{"hung?", row("background", func(r *record.Record) {
			r.Subagents = map[string]record.Sub{"a": {Status: "running", MovedAt: ago(2 * time.Hour)}}
		})},
		{"waits", row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}} })}, // no reading yet
		{"waits", row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell", MovedAt: ago(time.Minute)}} })},
		{"quiet", row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell", MovedAt: ago(20 * time.Minute)}} })},
		// groom's 31-hour `until grep` loops
		{"hung?", row("background", func(r *record.Record) {
			r.Background = []record.Bg{{Type: "shell", Command: "until grep -q rc= out; do sleep 30; done", MovedAt: ago(31 * time.Hour)}}
		})},
		// one moving piece keeps the spinner; a monitor's silence is normal
		{"waits", row("background", func(r *record.Record) {
			r.Background = []record.Bg{{Type: "shell", MovedAt: ago(31 * time.Hour)}, {Type: "shell", MovedAt: ago(time.Minute)}}
		})},
		{"waits", row("background", func(r *record.Record) {
			r.Background = []record.Bg{{Type: "shell", MovedAt: ago(31 * time.Hour)}, {Type: "monitor"}}
		})},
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

func TestTheAgentThatRangIsMarkedUntilThePersonVisitsIt(t *testing.T) {
	m := newModel("s")
	rec := row("awaiting", func(r *record.Record) { r.Rang = record.Rang{At: ago(time.Second)} }).Rec
	away := map[string]tmux.Pane{"%1": {ID: "%1", Session: "0", Window: 1}}
	m.apply(snapMsg{recs: []record.Record{rec}, panes: away, at: t0})
	if !m.rows()[0].Rang || !strings.Contains(ansi.Strip(List(m.rows(), m.seen, t0, "", 44)[1].Text), bellGlyph) {
		t.Fatal("an unvisited bell should be marked")
	}
	here := map[string]tmux.Pane{"%1": {ID: "%1", Session: "0", Window: 1, Active: true, WindowActive: true}}
	m.apply(snapMsg{recs: []record.Record{rec}, panes: here, at: t0})
	if m.rows()[0].Rang {
		t.Fatal("visiting the pane clears the mark")
	}
}

func TestASetAsideAgentRecedesUnlessItAsks(t *testing.T) {
	seen := map[string]Seen{"s": {Seq: 1, At: t0}}
	done := row("awaiting", nil)
	done.Pane.Parked = true
	if st := Classify(done, seen, t0); st.Word != "park" || st.Needs || !st.Idle {
		t.Errorf("parked done: %+v", st)
	}
	wait := row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}}; r.LastRequest = ago(time.Hour) })
	wait.Pane.Collapsed = true
	if st := Classify(wait, seen, t0); st.Word != "min" || st.Needs || st.Spin == nil {
		t.Errorf("collapsed miss: %+v", st)
	}
	asks := row("blocked", func(r *record.Record) { r.Blocked = map[string]record.Cause{"x": {Reason: "question"}} })
	asks.Pane.Parked = true
	if st := Classify(asks, seen, t0); st.Word != "asks" || !st.Needs {
		t.Errorf("parked asks: %+v", st)
	}
}

func TestListLaysOutWindowsAgentsAndCounts(t *testing.T) {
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
	for _, want := range []string{"1 w", "└! ", " api ", "cache", "ctx", "\uf489 1", "\U000f06a9 Ⓢ Ⓢ Ⓕ ", "asks", "wants Bash", "4:00", "23%", "2 web", "└◇ web", "idle", "cold", "\uf489 0"} {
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

func TestASessionSpinsWhileAnyOfItsOwnWorkRuns(t *testing.T) {
	seen := map[string]Seen{"s": {Seq: 1, At: t0}}
	subs := row("background", func(r *record.Record) { r.Subagents = map[string]record.Sub{"a": {StartedAt: ago(time.Minute)}} })
	shell := row("background", func(r *record.Record) { r.Background = []record.Bg{{Type: "shell"}} })
	done := row("awaiting", nil)
	if Classify(subs, seen, t0).Spin == nil || Classify(shell, seen, t0).Spin == nil || Classify(done, seen, t0).Spin != nil {
		t.Fatal("subagents and shells spin; a finished session does not")
	}
}

func TestTextKeepsAAAOnTheTintsAndBars(t *testing.T) {
	if r := (luminance(Text) + 0.05) / (luminance(BarEmpty) + 0.05); r < 7 { // the only colour bars write on empty cells
		t.Errorf("text on %s: %.2f:1", BarEmpty, r)
	}
	// The person chose highlights strong enough to see over AAA here: AA (4.5:1) on the tints.
	for _, bg := range []string{HereWindow, HerePane} {
		for _, c := range []string{Red, Amber, Green, Text, Dim} {
			if r := (luminance(c) + 0.05) / (luminance(bg) + 0.05); r < 4.5 {
				t.Errorf("%s on %s: %.2f:1", c, bg, r)
			}
		}
	}
	for _, fill := range []string{Green, Amber, Red, Dim, Text} { // dark figures on a filled bar
		if r := (luminance(fill) + 0.05) / (luminance(Background) + 0.05); r < 7 {
			t.Errorf("%s under %s: %.2f:1", Background, fill, r)
		}
	}
	for _, c := range modelColour {
		if r := (luminance(c) + 0.05) / (luminance(Background) + 0.05); r < 7 {
			t.Errorf("model %s: %.2f:1", c, r)
		}
	}
}

func TestBlockAtEveryWidth(t *testing.T) {
	a := row("background", func(r *record.Record) {
		r.Context = &record.Context{Tokens: 450_000, Window: 1_000_000}
		r.Subagents = map[string]record.Sub{"1": {Model: "claude-sonnet-5-5"}, "2": {Model: "fable"}}
		r.Background = []record.Bg{{Type: "shell"}}
		r.Version = "2.1.320"
	})
	Newest = "2.1.323"
	defer func() { Newest = "" }()
	for _, w := range []int{30, 40, 60} {
		lines := List([]Row{a}, map[string]Seen{"s": {Seq: 1, At: t0}}, t0, "s", w)
		if len(lines) != 4 {
			t.Fatalf("%d: %d lines", w, len(lines))
		}
		for _, l := range lines {
			if got := ansi.StringWidth(l.Text); got != w {
				t.Fatalf("%d: width %d: %q", w, got, ansi.Strip(l.Text))
			}
		}
		if w == 60 && !strings.Contains(ansi.Strip(lines[2].Text), "↑3") {
			t.Errorf("version behind missing: %q", ansi.Strip(lines[2].Text))
		}
	}
}

// Like a segment display: shells and subagents sit in the same columns on every agent, busy or not.
func TestSegmentsHoldTheirColumns(t *testing.T) {
	busy := row("background", func(r *record.Record) {
		r.Session = "a"
		r.Background = []record.Bg{{Type: "shell"}}
		r.Subagents = map[string]record.Sub{"1": {Model: "fable"}}
	})
	busy.Pane.Name = "short"
	quiet := row("awaiting", func(r *record.Record) { r.Session = "b" })
	quiet.Pane.Name, quiet.Pane.Index = "a-much-longer-name", 1
	lines := List([]Row{busy, quiet}, map[string]Seen{"a": {Seq: 1, At: t0}, "b": {Seq: 1, At: t0}}, t0, "", 44)
	col := func(l Line, s string) int {
		p := ansi.Strip(l.Text)
		return ansi.StringWidth(p[:strings.Index(p, s)])
	}
	if col(lines[1], "") != col(lines[4], "") || col(lines[1], "\U000f06a9") != col(lines[4], "\U000f06a9") {
		t.Errorf("segments moved:\n%s\n%s", ansi.Strip(lines[1].Text), ansi.Strip(lines[4].Text))
	}
}

func TestStuckIsMostOfTheCallsOwnTimeout(t *testing.T) {
	call := func(d time.Duration, timeout int64) Row {
		return row("working", func(r *record.Record) {
			r.BashTimeout = 600_000
			r.Fg = map[string]record.Fg{"c": {Tool: "Bash", StartedAt: ago(d), Timeout: timeout}}
		})
	}
	for _, c := range []struct {
		r    Row
		want string
	}{
		{call(5*time.Minute, 0), "tools"},       // half the session's 10m default
		{call(9*time.Minute, 0), "stuck"},       // past 80% of it
		{call(5*time.Minute, 300_000), "stuck"}, // all of its own 5m
		{call(20*time.Minute, 3_600_000), "tools"},
	} {
		if got := word(c.r); got != c.want {
			t.Errorf("%v: got %s want %s", c.r.Rec.Fg, got, c.want)
		}
	}
}

func TestATaggedAgentStillShowsItsAddress(t *testing.T) {
	a := row("awaiting", func(r *record.Record) { r.Address = "claude-a1" })
	a.Pane.Tag = "main"
	line := ansi.Strip(List([]Row{a}, map[string]Seen{"s": {Seq: 1, At: t0}}, t0, "", 44)[1].Text)
	if !strings.Contains(line, "main claude-a1") {
		t.Errorf("got %q", line)
	}
}

func TestAWaitTellsJobsFromPollsAndTimesItsNewestStart(t *testing.T) {
	r := row("background", func(r *record.Record) {
		r.Background = []record.Bg{
			{Type: "shell", Command: "until ssh host grep -q done log; do sleep 300; done", FirstSeen: ago(80 * time.Minute)},
			{Type: "shell", Command: "go test -count=20 ./...", FirstSeen: ago(7 * time.Minute)},
		}
	})
	st := Classify(r, map[string]Seen{"s": {Seq: 1, At: t0}}, t0)
	if st.Detail != "waits on 1 job, 1 poll" {
		t.Errorf("detail %q", st.Detail)
	}
	line := ansi.Strip(List([]Row{r}, map[string]Seen{"s": {Seq: 1, At: t0}}, t0, "", 44)[3].Text)
	if !strings.HasSuffix(strings.TrimSpace(line), "7m00") {
		t.Errorf("want the newest start's age at the right: %q", line)
	}
}

// A circled letter is drawn big only with a blank cell after it, so each one, and each count, keeps one.
func TestModelLettersKeepABlankCellAfterThem(t *testing.T) {
	few := row("background", func(r *record.Record) {
		r.Subagents = map[string]record.Sub{"1": {Model: "fable", StartedAt: 1}, "2": {Model: "sonnet", StartedAt: 2}}
	})
	if got := ansi.Strip(subSeg(few.Rec, false)); got != "\U000f06a9 Ⓕ Ⓢ     " {
		t.Errorf("letters: %q", got)
	}
	many := row("background", func(r *record.Record) {
		r.Subagents = map[string]record.Sub{}
		for i, m := range []string{"fable", "fable", "fable", "sonnet", "sonnet"} {
			r.Subagents[strconv.Itoa(i)] = record.Sub{Model: m}
		}
	})
	if got := ansi.Strip(subSeg(many.Rec, false)); got != "\U000f06a9 Ⓕ 3 Ⓢ 2 " {
		t.Errorf("counts: %q", got)
	}
}

func TestTheWindowRuleNamesItsProject(t *testing.T) {
	for in, want := range map[string]string{
		homeDir + "/ws/claude/plugins/personal/pulse":                      "personal/pulse",
		homeDir + "/ws/claude/plugins/personal/pulse/.worktrees/attention": "personal/pulse",
		homeDir + "/Scratch": "~/Scratch",
		"":                   "",
	} {
		if got := project(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	r := row("awaiting", func(r *record.Record) { r.Cwd = "/x/ws/pulse" })
	head := ansi.Strip(List([]Row{r}, map[string]Seen{"s": {Seq: 1, At: t0}}, t0, "", 40)[0].Text)
	if !strings.HasSuffix(head, "─ ws/pulse ─") || ansi.StringWidth(head) != 40 {
		t.Errorf("head %q", head)
	}
	if head := ansi.Strip(List([]Row{r}, nil, t0, "", 12)[0].Text); strings.Contains(head, "pulse") {
		t.Errorf("too narrow for the project, still shown: %q", head)
	}
}

func TestInspectOffersAFreshSessionFromAHandover(t *testing.T) {
	now := time.UnixMilli(10_000_000)
	r := Row{Rec: record.Record{Session: "s1", State: "awaiting", Handover: true}}
	got := ansi.Strip(strings.Join(Inspect(r, nil, now, "", nil, 100), "\n"))
	if !strings.Contains(got, "f: a fresh session from it") {
		t.Fatalf("no fresh-session offer in:\n%s", got)
	}
	if c := freshCommand("s1"); !strings.Contains(c, "~/.local/state/pulse/handover/s1.md") || !strings.Contains(c, "claude --resume s1") {
		t.Fatalf("fresh command: %s", c)
	}
}

func TestAJudgedYesShowsAmberCheckNotDone(t *testing.T) {
	now := time.UnixMilli(10_000_000)
	r := Row{Rec: record.Record{Session: "s1", State: "awaiting", MayNeed: 0.83, Since: now.UnixMilli()}}
	s := classify(r, nil, now)
	if s.Word != "check" || !s.Needs || !strings.Contains(s.Detail, "83%") {
		t.Fatalf("got %+v", s)
	}
	r.Rec.MayNeed = 0
	if s := classify(r, nil, now); s.Word == "check" {
		t.Fatalf("no judgment still shows check: %+v", s)
	}
}

func TestAgyIdleIsSeenVsUnseenNotCacheCold(t *testing.T) {
	seen := map[string]Seen{"s": {Seq: 1, At: t0}}
	// Brand-new agy session (no turns yet) is idle, without "cache cold".
	fresh := row("awaiting", func(r *record.Record) {
		r.Host = "agy"
		r.CacheTTL = 0
		r.LastRequest = 0
		r.Since = ago(time.Minute)
	})
	if st := Classify(fresh, seen, t0); st.Word != "idle" || st.Needs || strings.Contains(st.Detail, "cache") {
		t.Fatalf("fresh agy: got %+v", st)
	}

	// Finished turn, unseen even 20 minutes later -> still done (needs eyes).
	unseen := row("awaiting", func(r *record.Record) {
		r.Host = "agy"
		r.CacheTTL = 0
		r.LastRequest = ago(21 * time.Minute)
		r.Since = ago(20 * time.Minute)
	})
	unseen.Been = t0.Add(-25 * time.Minute)
	if st := Classify(unseen, seen, t0); st.Word != "done" || !st.Needs {
		t.Fatalf("unseen agy: got %+v", st)
	}

	// Once visited after Since -> idle, no "cache cold".
	unseen.Been = t0.Add(-10 * time.Minute)
	if st := Classify(unseen, seen, t0); st.Word != "idle" || st.Needs || strings.Contains(st.Detail, "cache") {
		t.Fatalf("seen agy: got %+v", st)
	}
}

func TestAgyRenderingOmitsCacheBarAndShowsAlert(t *testing.T) {
	seen := map[string]Seen{"s": {Seq: 1, At: t0}}
	r := row("working", func(r *record.Record) {
		r.Host = "agy"
		r.CacheTTL = 0
		r.Model = "Gemini 4 Neon (Medium)"
		r.Context = &record.Context{Tokens: 250_000, Window: 1_000_000}
	})
	lines := List([]Row{r}, seen, t0, "s", 44)
	joined := ansi.Strip(lines[2].Text) // line 2 of the agent card (after window heading + line 1)
	if strings.Contains(joined, "cache") || !strings.Contains(joined, "25% ctx") {
		t.Fatalf("agy line 2 should omit cache bar and show ctx: %q", joined)
	}

	r.Rec.CacheAlert = &record.CacheAlert{Kind: "thrash", Detail: "prefix thrashing (3 rapid turns <50% hit)"}
	lines = List([]Row{r}, seen, t0, "s", 44)
	joined = ansi.Strip(lines[2].Text)
	if !strings.Contains(joined, "⚠ thrash") || !strings.Contains(joined, "25% ctx") {
		t.Fatalf("agy line 2 with alert: %q", joined)
	}

	insp := ansi.Strip(strings.Join(Inspect(r, seen, t0, "2.1.99", nil, 80), "\n"))
	if strings.Contains(insp, "· cc") || !strings.Contains(insp, "· agy") {
		t.Fatalf("agy inspect model line should say agy, not cc:\n%s", insp)
	}
	if !strings.Contains(insp, "⚠ prefix thrashing") {
		t.Fatalf("agy inspect missing cache alert:\n%s", insp)
	}
}

func TestStuckPaneDialogEscalatesToAsks(t *testing.T) {
	seen := map[string]Seen{"s": {Seq: 1, At: t0}}
	r := row("working", nil)
	r.Dialog = "permission dialog"
	st := Classify(r, seen, t0)
	if st.Word != "asks" || !st.Needs || !strings.Contains(st.Detail, "permission dialog") {
		t.Fatalf("expected asks for stuck dialog, got %+v", st)
	}
}

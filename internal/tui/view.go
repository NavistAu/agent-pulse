package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"pulse/internal/badge"
	"pulse/internal/record"
	"pulse/internal/tmux"
)

// Colours for a dark terminal; Background is the reference text is tested against (7:1, WCAG AAA).
const (
	Background = "#080808"
	Red        = "#ff8787"
	Amber      = "#ffaf00"
	Green      = "#87d787"
	Text       = "#d0d0d0"
	Dim        = "#a8a8a8"
	Current    = "#00afff" // the person's tmux theme: the current window's tab
	TbName     = "#5fff00" // tmux-bridge name, as the pane border draws it
	PaneTag    = "#af87ff" // pane tag (@pane_tag): the border's #af5fff, lifted to 7:1
	Faint      = "#585858" // rules and idle bars only, never text that must be read
)

// Window colours, one hue per window by its index, kept off the state colours' hues. Each has a
// full-strength shade for its bar (a mark, held to 3:1 on Background) and a lighter one for its
// name (text, held to 7:1).
var windowColours = []struct{ Bar, Text string }{
	{"#0087ff", "#5fafff"}, // blue
	{"#ff5f00", "#ff875f"}, // orange
	{"#af00ff", "#d787ff"}, // purple
	{"#00afd7", "#5fd7ff"}, // cyan
	{"#d700af", "#ff87d7"}, // magenta
	{"#ffd700", "#ffff87"}, // yellow
	{"#00d787", "#5fffaf"}, // spring
	{"#afd700", "#d7ff5f"}, // lime
}

func fg(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }

var (
	red, amber, green, text, dim = fg(Red), fg(Amber), fg(Green), fg(Text), fg(Dim)
	faint, current               = fg(Faint), fg(Current)
)

const (
	staleAfter = 12 * time.Second // the mod renews every 5 s
	longCall   = 3 * time.Minute
	longWait   = 10 * time.Minute // an unbounded wait this old is worth a look
	ghostFor   = 30 * time.Second // an ended session keeps its row this long
	refresh    = 100 * time.Millisecond
)

// Row is one Claude session and the pane it runs in (zero Pane when the pane is not on this server).
// Ended is set while a session that disappeared keeps its row.
type Row struct {
	Rec    record.Record
	Pane   tmux.Pane
	Ended  time.Time
	Been   time.Time // when the person was last in this session's pane
	Rang   bool      // it rang the bell since the person was last in its pane
	Dialog string    // non-empty when an unanswered interactive dialog was spotted in the pane
}

// Seen is when a session's seq last changed, to spot a writer that stopped renewing.
type Seen struct {
	Seq int64
	At  time.Time
}

// Rows orders sessions by where they live in tmux, so the list never reorders itself.
func Rows(recs []record.Record, panes map[string]tmux.Pane) []Row {
	rows := make([]Row, 0, len(recs))
	for _, r := range recs {
		rows = append(rows, Row{Rec: r, Pane: panes[r.Tmux.Pane]})
	}
	sortRows(rows)
	return rows
}

func sortRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i].Pane, rows[j].Pane
		if (a.ID == "") != (b.ID == "") {
			return b.ID == "" // unknown panes last
		}
		if a.Session != b.Session {
			return a.Session < b.Session
		}
		if a.Window != b.Window {
			return a.Window < b.Window
		}
		if a.Index != b.Index {
			return a.Index < b.Index
		}
		return rows[i].Rec.Session < rows[j].Rec.Session
	})
}

// dur is a compact elapsed time: 41s, 1m02, 12m, 1h05, 3d.
func dur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < 10*time.Minute:
		return fmt.Sprintf("%dm%02d", int(d/time.Minute), int(d%time.Minute/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02d", int(d/time.Hour), int(d%time.Hour/time.Minute))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func age(ms int64, now time.Time) time.Duration { return now.Sub(time.UnixMilli(ms)) }

// fit cuts or pads a styled string to exactly w cells; right aligns it instead.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-ansi.StringWidth(s))
}

func right(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	return strings.Repeat(" ", w-ansi.StringWidth(s)) + s
}

// Name is what a session is called: its pane's tag, its pane's tmux-bridge name, the name other
// agents message it by, or its folder.
func Name(r Row) string {
	if r.Pane.Tag != "" { // the pane's tag (Alt+T) renames it
		return r.Pane.Tag
	}
	if r.Pane.Name != "" {
		return r.Pane.Name
	}
	if r.Rec.Address != "" { // what other agents message it by
		return r.Rec.Address
	}
	return filepath.Base(r.Rec.Cwd)
}

// cacheLeft is how long the prompt cache has before it expires; false when it has no reading.
func cacheLeft(rec record.Record, now time.Time) (time.Duration, bool) { return rec.CacheLeft(now) }

// cacheFrac is the share of the cache's lifetime still left; 0 when it is cold or its lifetime unknown.
func cacheFrac(rec record.Record, left time.Duration) float64 {
	if rec.CacheTTL == 0 {
		return 0
	}
	return float64(max(left, 0)) / float64(time.Duration(rec.CacheTTL)*time.Millisecond)
}

// Status is what a session is doing, as the person needs to know it.
type Status struct {
	Word   string // five cells at most
	Glyph  string // what stands for it when it does not move
	Style  lipgloss.Style
	Spin   []rune // frames of the one spinner the row may have, while work of its own runs; nil when none
	Needs  bool   // the person should act
	Idle   bool   // nothing to see: done and out of cache, or ended
	Detail string // the sentence the inspection pane leads with
}

// Classify reads a session's state from its record, at now. An agent the person set aside (parked,
// or its pane collapsed) recedes like an idle one and needs nothing, unless it asks or failed.
func Classify(r Row, seen map[string]Seen, now time.Time) Status {
	st := classify(r, seen, now)
	if !r.Pane.Parked && !r.Pane.Collapsed || st.Word == "asks" || st.Word == "you" || st.Word == "fail" || st.Word == "ended" {
		return st
	}
	word, glyph, why := "park", "z", "parked"
	if !r.Pane.Parked {
		word, glyph, why = "min", "_", "collapsed"
	}
	return Status{Word: word, Glyph: glyph, Style: dim, Spin: st.Spin, Idle: true, Detail: why + " · " + st.Detail}
}

func classify(r Row, seen map[string]Seen, now time.Time) Status {
	rec := r.Rec
	if !r.Ended.IsZero() {
		return Status{Word: "ended", Glyph: "░", Style: dim, Idle: true, Detail: "ended " + dur(now.Sub(r.Ended)) + " ago"}
	}
	if s, ok := seen[rec.Session]; ok && now.Sub(s.At) > staleAfter {
		return Status{Word: "lost", Glyph: "×", Style: red, Needs: true,
			Detail: "no heartbeat for " + dur(now.Sub(s.At)) + ": hung or gone"}
	}
	if r.Dialog != "" && rec.State != "blocked" && rec.State != "person" && rec.State != "failed" {
		return Status{Word: "asks", Glyph: "!", Style: red.Bold(true), Needs: true, Detail: "asks: " + r.Dialog}
	}
	left, hasCache := cacheLeft(rec, now)
	since := now.Sub(time.UnixMilli(rec.Since))
	switch rec.State {
	case "blocked":
		reason := "attention"
		if k := sortedKeys(rec.Blocked); len(k) > 0 {
			reason = rec.Blocked[k[0]].Reason
		}
		return Status{Word: "asks", Glyph: "!", Style: red.Bold(true), Needs: true, Detail: "asks: " + reason}
	case "person":
		return Status{Word: "you", Glyph: "◉", Style: red.Bold(true), Needs: true, Detail: "waits on you: " + rec.Waits}
	case "failed":
		return Status{Word: "fail", Glyph: "✗", Style: red.Bold(true), Needs: true, Detail: "failed: " + rec.Failed}
	case "unsure":
		return Status{Word: "check", Glyph: "?", Style: amber, Needs: true, Detail: "stopped without saying it was done"}
	case "awaiting":
		if rec.MayNeed > 0 { // judged, not declared: amber, never the red of a declared wait
			return Status{Word: "check", Glyph: "?", Style: amber, Needs: true,
				Detail: fmt.Sprintf("may need you (judged %.0f%%)", rec.MayNeed*100)}
		}
		if rec.Host == "agy" {
			// agy uses implicit prefix caching with no fixed TTL: stay done until the person
			// visits the pane (or before any turn has run), then settle to idle.
			if rec.LastRequest == 0 || (!r.Been.IsZero() && !r.Been.Before(time.UnixMilli(rec.Since))) {
				return Status{Word: "idle", Glyph: "◇", Style: dim, Idle: true, Detail: "idle"}
			}
			return Status{Word: "done", Glyph: "◆", Style: green.Bold(true), Needs: true, Detail: "finished"}
		}
		// With no reading yet (just loaded), judge by how long it has been finished.
		if left > 0 || (!hasCache && since < time.Duration(max(rec.CacheTTL, 300_000))*time.Millisecond) {
			return Status{Word: "done", Glyph: "◆", Style: green.Bold(true), Needs: true, Detail: "finished"}
		}
		return Status{Word: "idle", Glyph: "◇", Style: dim, Idle: true, Detail: "idle · cache cold"}
	case "waiting":
		return cold(Status{Word: "peer", Glyph: "⇄", Style: dim, Detail: "waiting on " + rec.Peer}, rec, left, hasCache)
	case "sleeping":
		d, ok := badge.NextWake(rec.Crons, now)
		if ok && hasCache && d < left {
			return Status{Word: "loop", Glyph: "↻", Style: dim, Detail: "next wakeup in " + dur(d) + ", inside the cache"}
		}
		detail := "waits for a wakeup"
		if ok {
			detail = "waits for a wakeup in " + dur(d) + ", after the cache expires"
		}
		return cold(waits(detail, since), rec, left, hasCache)
	case "background":
		n := map[string]int{}
		for _, b := range rec.Background {
			if b.Type != "subagent" {
				n[bgKind(b)]++
			}
		}
		what := "its subagents"
		if len(n) > 0 {
			var parts []string
			for _, k := range []string{"job", "poll", "monitor", "shell"} {
				if n[k] > 0 {
					parts = append(parts, fmt.Sprintf("%d %s%s", n[k], k, plural(n[k])))
				}
			}
			what = strings.Join(parts, ", ")
		}
		// the spinner means motion, not existence: work silent past quietAfter stands still
		switch silent := age(progress(rec, now), now); {
		case silent > hungAfter:
			return cold(Status{Word: "hung?", Glyph: "✗", Style: red.Bold(true), Needs: true,
				Detail: what + ": no output for " + dur(silent)}, rec, left, hasCache)
		case silent > quietAfter:
			return cold(Status{Word: "quiet", Glyph: "◌", Style: amber.Bold(true),
				Detail: what + ": no output for " + dur(silent)}, rec, left, hasCache)
		}
		if len(n) > 0 {
			w := waits("waits on "+what, since)
			w.Spin = shellFrames
			return cold(w, rec, left, hasCache)
		}
		return cold(Status{Word: "subs", Glyph: "◌", Style: text, Spin: agentFrames, Detail: "main idle while its subagents run"}, rec, left, hasCache)
	case "working":
		switch {
		case rec.Compacting > 0:
			return Status{Word: "cmpct", Style: amber, Spin: mainFrames, Detail: "compacting the conversation"}
		case len(rec.Fg) > 0:
			for _, id := range byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt }) {
				f := rec.Fg[id]
				if d, limit := age(f.StartedAt, now), callLimit(f, rec); d > limit*stuckAt/100 {
					return Status{Word: "stuck", Style: amber.Bold(true), Spin: mainFrames, Needs: true,
						Detail: f.Tool + " " + dur(d) + " of " + dur(limit)}
				}
			}
			return Status{Word: "tools", Style: text, Spin: mainFrames, Detail: "running tools"}
		}
		return Status{Word: "think", Style: text, Spin: mainFrames, Detail: "thinking"}
	}
	return Status{Word: rec.State, Glyph: " ", Style: dim, Detail: rec.State}
}

// pollWords mark a background command that waits rather than works: a loop around sleep, a watch,
// a follow. shortcut: read from the command's words, not what it does; a poll that does real work
// between sleeps reads as a poll.
var pollWords = []string{"sleep ", "until ", "while ", "watch ", "tail -f", "inotifywait", "fswatch"}

// bgKind sorts a background task: a monitor, a poll (a command that waits on something else), a job
// (a command doing work of its own), or a shell whose command is unknown.
func bgKind(b record.Bg) string {
	if b.Type == "monitor" {
		return "monitor"
	}
	c := b.Command
	if c == "" {
		c = b.Description
	}
	if c == "" {
		return "shell"
	}
	for _, w := range pollWords {
		if strings.Contains(c, w) {
			return "poll"
		}
	}
	return "job"
}

// Background work silent this long stands still (quiet), and this long is likely hung. Measured on
// past subagent transcripts: a healthy one goes over 11 minutes without a write about once in a
// thousand gaps (design doc §1). The mod's HUNG_AFTER matches hungAfter.
const (
	quietAfter = 10 * time.Minute
	hungAfter  = time.Hour
)

// progress is when any of a session's background shells or subagents last wrote. A monitor (quiet is
// its normal) or a piece pulse has no reading for yet counts as moving now: no reading is no evidence.
func progress(rec record.Record, now time.Time) int64 {
	var at int64
	for _, b := range rec.Background {
		switch {
		case b.Type == "subagent":
		case b.Type == "monitor" || b.MovedAt == 0:
			return now.UnixMilli()
		default:
			at = max(at, b.MovedAt)
		}
	}
	for _, s := range rec.Subagents {
		if s.MovedAt == 0 {
			return now.UnixMilli()
		}
		at = max(at, s.MovedAt)
	}
	if at == 0 {
		return now.UnixMilli()
	}
	return at
}

// lastStarted is when the newest of a session's background work began: how long since it last set
// anything going. Zero when none runs.
func lastStarted(rec record.Record) int64 {
	var at int64
	for _, b := range rec.Background {
		at = max(at, b.FirstSeen)
	}
	for _, s := range rec.Subagents {
		at = max(at, s.StartedAt)
	}
	return at
}

// cold turns a wait whose prompt cache has expired into a miss: whatever it waits on, its return
// pays to write the whole context to the cache again.
func cold(s Status, rec record.Record, left time.Duration, hasCache bool) Status {
	if !hasCache || left > 0 {
		return s
	}
	d := s.Detail + "; the cache expired " + dur(-left) + " ago"
	if c := rec.Context; c != nil && c.Tokens > 0 {
		d += ", its return re-caches " + kTokens(c.Tokens) + " tokens"
	}
	return Status{Word: "miss", Glyph: "❄", Style: red.Bold(true), Needs: true, Spin: s.Spin, Detail: d}
}

// stuckAt is how much of its timeout a call may use before it counts as stuck, in percent.
const stuckAt = 80

// callLimit is how long a foreground call may run: a Bash call's own timeout, else the session's
// default; other tools have none, so longCall stands in.
func callLimit(f record.Fg, rec record.Record) time.Duration {
	switch {
	case f.Timeout > 0:
		return time.Duration(f.Timeout) * time.Millisecond
	case f.Tool == "Bash" && rec.BashTimeout > 0:
		return time.Duration(rec.BashTimeout) * time.Millisecond
	case f.Tool == "Bash":
		return 2 * time.Minute // the engine's own default
	}
	return longCall * 100 / stuckAt
}

// waits is an unbounded wait: amber, and wanting a look once it is old.
func waits(detail string, d time.Duration) Status {
	s := Status{Word: "waits", Glyph: "⧗", Style: amber, Detail: detail}
	if d > longWait {
		s.Style, s.Needs = amber.Bold(true), true
	}
	return s
}

// One spinner per agent, its kind telling who works: the main loop, its subagents, or its shells.
var (
	mainFrames  = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	agentFrames = []rune("⣾⣽⣻⢿⡿⣟⣯⣷")
	shellFrames = []rune("◐◓◑◒")
)

func spinner(f []rune, now time.Time) string {
	return string(f[(now.UnixMilli()/100)%int64(len(f))])
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// byStart keeps entries in the order they began.
func byStart[V any](m map[string]V, at func(V) int64) []string {
	keys := sortedKeys(m)
	sort.SliceStable(keys, func(i, j int) bool { return at(m[keys[i]]) < at(m[keys[j]]) })
	return keys
}

// shortModel turns "claude-sonnet-5-5" into "sonnet", "" into "default".
func shortModel(m string) string {
	if m == "" {
		return "default"
	}
	for _, f := range []string{"fable", "opus", "sonnet", "haiku"} {
		if strings.Contains(m, f) {
			return f
		}
	}
	return m
}

// subagentCounts is the number of running subagents and "2 sonnet 1 fable": by model, most first.
func subagentCounts(rec record.Record) (int, string) {
	n := map[string]int{}
	total := 0
	for _, s := range rec.Subagents {
		n[shortModel(s.Model)]++
		total++
	}
	if total == 0 && len(rec.Agents) > 0 { // a mod too old to report SubagentStart
		total = len(rec.Agents)
		n["default"] = total
	}
	keys := sortedKeys(n)
	sort.SliceStable(keys, func(i, j int) bool { return n[keys[i]] > n[keys[j]] })
	var parts []string
	for _, k := range keys {
		parts = append(parts, strconv.Itoa(n[k])+" "+k)
	}
	return total, strings.Join(parts, " ")
}

// shells is the session's running shells and monitors, foreground and background.
func shells(rec record.Record) int {
	n := len(rec.Fg)
	for _, b := range rec.Background {
		if b.Type != "subagent" {
			n++
		}
	}
	return n
}

// windowColour is a window's colours, by its index.
func windowColour(w int) (bar, text string) {
	n := len(windowColours)
	c := windowColours[(w%n+n)%n]
	return c.Bar, c.Text
}

// clock is m:ss.
func clock(d time.Duration) string {
	return fmt.Sprintf("%d:%02d", int(d/time.Minute), int(d%time.Minute/time.Second))
}

var homeDir, _ = os.UserHomeDir()

// Inspect is the inspection pane's lines for one session, w cells wide.
func Inspect(r Row, seen map[string]Seen, now time.Time, newest string, burn []float64, w int) []string {
	rec := r.Rec
	st := Classify(r, seen, now)
	_, nameColour := windowColour(r.Pane.Window)
	title := fg(nameColour).Bold(true).Render(Name(r))
	if r.Pane.Name != "" {
		title = fg(TbName).Render("⚇ ") + title
	}
	if r.Pane.Tag != "" {
		title += " " + fg(PaneTag).Render("❖ "+r.Pane.Tag)
	}
	if a := r.Rec.Address; a != "" && a != Name(r) {
		title += " " + dim.Render("→ "+a)
	}
	title += " "
	out := []string{title + faint.Render(strings.Repeat("─", max(0, w-ansi.StringWidth(title))))}
	lead := st.Style.Render(st.Detail)
	if rec.Since > 0 {
		lead += dim.Render(" · " + dur(age(rec.Since, now)))
	}
	out = append(out, fit(lead, w))
	label := func(s string) string { return dim.Render(fit(s, 8)) }
	if left, ok := cacheLeft(rec, now); ok {
		v := dim.Render("cold")
		if left > 0 {
			v = text.Render(clock(left) + " left")
		}
		out = append(out, label("cache")+meter(cacheFrac(rec, left), 10, amber)+" "+v)
	} else if rec.CacheAlert != nil {
		out = append(out, fit(label("cache")+amber.Render("⚠ "+rec.CacheAlert.Detail), w))
	}
	if c := rec.Context; c != nil && c.Window > 0 {
		f := float64(c.Tokens) / float64(c.Window)
		out = append(out, label("context")+meter(f, 10, text)+" "+text.Render(fmt.Sprintf("%d%%", int(f*100)))+
			dim.Render(" "+kTokens(c.Tokens)+"/"+kTokens(c.Window)))
	}
	if rec.Model != "" || rec.Version != "" {
		v := text.Render(shortModel(rec.Model))
		switch {
		case rec.Host == "agy" && rec.Version != "":
			v += dim.Render(" · agy ") + text.Render(rec.Version)
		case rec.Host == "agy":
			v += dim.Render(" · agy")
		default:
			v += dim.Render(" · cc ") + text.Render(rec.Version)
			if rec.Version != "" && newest != "" && rec.Version != newest {
				v += amber.Render(" < " + newest)
			}
		}
		out = append(out, label("model")+v)
	}
	if rec.StartedAt > 0 || rec.Cost > 0 {
		v := ""
		if rec.StartedAt > 0 {
			v = text.Render(dur(age(rec.StartedAt, now)))
		}
		if rec.Cost > 0 {
			v += dim.Render(" · ") + text.Render(fmt.Sprintf("$%.2f", rec.Cost))
		}
		if len(burn) > 1 {
			v += " " + amber.Render(sparkline(burn)) + dim.Render(fmt.Sprintf(" $%.2f/m", burn[len(burn)-1]))
		}
		out = append(out, label("age")+v)
	}
	if rec.Keepalives > 0 {
		out = append(out, label("kept")+text.Render(fmt.Sprintf("warm by %d keepalive", rec.Keepalives))+
			dim.Render(map[bool]string{true: "s", false: ""}[rec.Keepalives > 1]))
	}
	if rec.Handover {
		out = append(out, label("handed")+text.Render("over")+dim.Render(" · f: a fresh session from it, cheaper than a cold return"))
	}
	if t := rec.Tasks; t.Created > 0 {
		out = append(out, label("tasks")+meter(float64(t.Completed)/float64(t.Created), 10, green)+" "+
			text.Render(fmt.Sprintf("%d/%d", t.Completed, t.Created)))
	}
	where := strings.Replace(rec.Cwd, homeDir, "~", 1)
	if rec.Branch != "" {
		where = text.Render(rec.Branch) + dim.Render(" · "+where)
	}
	out = append(out, fit(label("branch")+where, w))
	if rec.Title != "" {
		out = append(out, fit(label("session")+dim.Render(rec.Title), w))
	}
	item := func(what, detail string, d time.Duration, s lipgloss.Style) string {
		return fit("  "+s.Render(fit(what, 9))+" "+dim.Render(detail), w-6) + right(dim.Render(dur(d)), 6)
	}
	var work []string
	for _, id := range byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt }) {
		f := rec.Fg[id]
		s := text
		if age(f.StartedAt, now) > longCall {
			s = amber
		}
		work = append(work, item(f.Tool, f.Command, age(f.StartedAt, now), s))
	}
	for _, b := range rec.Background {
		if b.Type == "subagent" {
			continue
		}
		d := b.Description
		if d == "" {
			d = b.Command
		}
		work = append(work, item(b.Type, d, age(b.FirstSeen, now), text))
	}
	for _, id := range byStart(rec.Subagents, func(s record.Sub) int64 { return s.StartedAt }) {
		s := rec.Subagents[id]
		work = append(work, item(s.Type, shortModel(s.Model), age(s.StartedAt, now), text))
	}
	for _, c := range rec.Crons {
		next := ""
		if d, ok := badge.NextWake([]record.Cron{c}, now); ok {
			next = " in " + dur(d)
		}
		work = append(work, fit("  "+dim.Render(fit("wakeup", 9))+" "+dim.Render(c.Schedule+next), w))
	}
	if len(work) > 0 {
		out = append(out, "", dim.Render("running"))
		out = append(out, work...)
	}
	return out
}

func kTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return strconv.Itoa(n)
}

// meter is a w-cell bar filled to f (0–1).
func meter(f float64, w int, s lipgloss.Style) string {
	n := max(0, min(w, int(f*float64(w)+0.5)))
	return s.Render(strings.Repeat("━", n)) + faint.Render(strings.Repeat("━", w-n))
}

// sparkline draws values as block heights, scaled to their own maximum.
func sparkline(v []float64) string {
	blocks := []rune("▁▂▃▄▅▆▇█")
	hi := 0.0
	for _, x := range v {
		hi = max(hi, x)
	}
	var b strings.Builder
	for _, x := range v {
		i := 0
		if hi > 0 {
			i = int(x / hi * float64(len(blocks)-1))
		}
		b.WriteRune(blocks[max(0, min(len(blocks)-1, i))])
	}
	return b.String()
}

// Headline counts sessions by what they ask of the person, the most urgent first, then the busy ones.
func Headline(rows []Row, seen map[string]Seen, now time.Time) string {
	var urgent, done, look, busy int
	for _, r := range rows {
		st := Classify(r, seen, now)
		switch {
		case st.Word == "asks" || st.Word == "you" || st.Word == "hung?" || st.Word == "fail" || st.Word == "lost" || st.Word == "miss":
			urgent++
		case st.Word == "done":
			done++
		case st.Needs:
			look++
		case st.Spin != nil:
			busy++
		}
	}
	var parts []string
	if urgent > 0 {
		parts = append(parts, red.Bold(true).Render(fmt.Sprintf("! %d", urgent)))
	}
	if done > 0 {
		parts = append(parts, green.Bold(true).Render(fmt.Sprintf("◆ %d", done)))
	}
	if look > 0 {
		parts = append(parts, amber.Render(fmt.Sprintf("⧗ %d", look)))
	}
	if busy > 0 {
		parts = append(parts, text.Render(fmt.Sprintf("● %d", busy)))
	}
	if len(parts) == 0 {
		return dim.Render("all quiet")
	}
	return strings.Join(parts, "  ")
}

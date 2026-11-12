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
	uv "github.com/charmbracelet/ultraviolet"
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
	Rec   record.Record
	Pane  tmux.Pane
	Ended time.Time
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

// Name is what a session is called: its pane's tmux-bridge name, or its folder.
func Name(r Row) string {
	if r.Pane.Name != "" {
		return r.Pane.Name
	}
	return filepath.Base(r.Rec.Cwd)
}

// cacheLeft is how long the prompt cache has before it expires; false when it has no reading.
func cacheLeft(rec record.Record, now time.Time) (time.Duration, bool) {
	if rec.LastRequest == 0 || rec.CacheTTL == 0 {
		return 0, false
	}
	return time.Duration(rec.CacheTTL)*time.Millisecond - age(rec.LastRequest, now), true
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

// Classify reads a session's state from its record, at now.
func Classify(r Row, seen map[string]Seen, now time.Time) Status {
	rec := r.Rec
	if !r.Ended.IsZero() {
		return Status{Word: "ended", Glyph: "░", Style: dim, Idle: true, Detail: "ended " + dur(now.Sub(r.Ended)) + " ago"}
	}
	if s, ok := seen[rec.Session]; ok && now.Sub(s.At) > staleAfter {
		return Status{Word: "lost", Glyph: "×", Style: red, Needs: true,
			Detail: "no heartbeat for " + dur(now.Sub(s.At)) + ": hung or gone"}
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
	case "failed":
		return Status{Word: "fail", Glyph: "✗", Style: red.Bold(true), Needs: true, Detail: "failed: " + rec.Failed}
	case "unsure":
		return Status{Word: "check", Glyph: "?", Style: amber, Needs: true, Detail: "stopped without saying it was done"}
	case "awaiting":
		// With no reading yet (just loaded), judge by how long it has been finished.
		if left > 0 || (!hasCache && since < time.Duration(max(rec.CacheTTL, 300_000))*time.Millisecond) {
			return Status{Word: "done", Glyph: "◆", Style: green.Bold(true), Needs: true, Detail: "done · your turn"}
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
		var other []string
		for _, b := range rec.Background {
			if b.Type != "subagent" {
				other = append(other, b.Type)
			}
		}
		if len(other) > 0 {
			w := waits("waits on "+strings.Join(other, ", "), since)
			w.Spin = shellFrames
			return cold(w, rec, left, hasCache)
		}
		return cold(Status{Word: "subs", Glyph: "◌", Style: text, Spin: agentFrames, Detail: "main idle while its subagents run"}, rec, left, hasCache)
	case "working":
		switch {
		case rec.Compacting > 0:
			return Status{Word: "cmpct", Style: amber, Spin: mainFrames, Detail: "compacting the conversation"}
		case len(rec.Fg) > 0:
			oldest := rec.Fg[byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt })[0]]
			if d := age(oldest.StartedAt, now); d > longCall {
				return Status{Word: "stuck", Style: amber.Bold(true), Spin: mainFrames, Needs: true,
					Detail: oldest.Tool + " running " + dur(d)}
			}
			return Status{Word: "tools", Style: text, Spin: mainFrames, Detail: "running tools"}
		}
		return Status{Word: "think", Style: text, Spin: mainFrames, Detail: "thinking"}
	}
	return Status{Word: rec.State, Glyph: " ", Style: dim, Detail: rec.State}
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

// Line is one screen line of the list and the session it belongs to ("" for none), for clicks.
type Line struct {
	Text    string
	Session string
}

// Column widths of an agent line.
const (
	colLead  = 5 // bar, tree glyph, pane index, space
	colState = 7 // glyph, space, word
	colFor   = 5
	colCtx   = 4
	colCache = 6
)

func nameWidth(w int) int { return w - colLead - 1 - colState - colFor - colCtx - colCache }

// Header labels the columns of the agent lines.
func Header(w int) string {
	if Layout != 0 {
		return dim.Render(fit("   #", colLead) + fit("agent", w-colLead-1-colState-colFor) + " " + fit("state", colState) + right("for", colFor))
	}
	return dim.Render(fit("   #", colLead) + fit("agent", nameWidth(w)) + " " + fit("state", colState) +
		right("for", colFor) + right("ctx", colCtx) + right("cache", colCache))
}

// List lays out every session under its window, three lines each, w cells wide.
func List(rows []Row, seen map[string]Seen, now time.Time, sel string, w int) []Line {
	var out []Line
	multi := false
	for _, r := range rows {
		if r.Pane.Session != rows[0].Pane.Session {
			multi = true
		}
	}
	same := func(a, b Row) bool {
		return a.Pane.Session == b.Pane.Session && a.Pane.Window == b.Pane.Window && (a.Pane.ID == "") == (b.Pane.ID == "")
	}
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && same(rows[i], rows[j]) {
			j++
		}
		out = append(out, windowLines(rows[i:j], multi, seen, now, sel, w)...)
		i = j
	}
	return out
}

func windowLines(rows []Row, multi bool, seen map[string]Seen, now time.Time, sel string, w int) []Line {
	p := rows[0].Pane
	idle := true
	for _, r := range rows {
		if !Classify(r, seen, now).Idle {
			idle = false
		}
	}
	barColour, nameColour := windowColour(p.Window)
	barStyle, nameStyle := fg(barColour), fg(nameColour).Bold(true)
	if idle { // the whole window is idle and out of cache: let it recede
		barStyle, nameStyle = faint, dim
	}
	bar := barStyle.Render("▎")
	label := fmt.Sprintf("%d %s", p.Window, p.WindowName)
	if multi {
		label = p.Session + ":" + label
	}
	if p.ID == "" {
		label = "not on this tmux server"
	}
	mark := " "
	if p.WindowActive {
		mark = current.Bold(true).Render("▸")
	}
	head := bar + mark + nameStyle.Render(label) + " "
	out := []Line{{Text: head + faint.Render(strings.Repeat("─", max(0, w-ansi.StringWidth(head))))}}
	for k, r := range rows {
		out = append(out, agentLines(r, k == len(rows)-1, bar, idle, seen, now, sel == r.Rec.Session, w)...)
	}
	return out
}

func agentLines(r Row, last bool, bar string, idle bool, seen map[string]Seen, now time.Time, selected bool, w int) []Line {
	rec := r.Rec
	st := Classify(r, seen, now)
	branch, stem := "├", "│"
	if last {
		branch, stem = "└", " "
	}
	idx := " "
	if r.Pane.ID != "" {
		idx = strconv.Itoa(r.Pane.Index)
	}
	idxStyle := dim
	if r.Pane.Active && r.Pane.WindowActive {
		idxStyle = current.Bold(true)
	}
	glyph := st.Glyph
	if st.Spin != nil {
		glyph = spinner(st.Spin, now)
	}
	nameStyle := text
	switch {
	case st.Needs:
		nameStyle = text.Bold(true)
	case st.Idle || idle:
		nameStyle = dim
	}
	since := ""
	if rec.Since > 0 {
		since = dur(age(rec.Since, now))
	}
	ctx := dim.Render("·")
	if c := rec.Context; c != nil && c.Window > 0 && c.Tokens > 0 {
		pct := c.Tokens * 100 / c.Window
		s := dim
		switch {
		case pct >= 90:
			s = red
		case pct >= 70:
			s = amber
		}
		ctx = s.Render(strconv.Itoa(pct) + "%")
	}
	cache := dim.Render("·")
	if left, ok := cacheLeft(rec, now); ok && r.Ended.IsZero() {
		switch {
		case left <= 0:
			cache = dim.Render("cold")
		case st.Needs && left < time.Minute:
			cache = red.Bold(true).Render(clock(left))
		case st.Needs:
			cache = amber.Render(clock(left))
		default:
			cache = dim.Render(clock(left))
		}
	}
	if selected {
		branch = "▶"
	}
	branchStyle := faint
	if selected {
		branchStyle = amber.Bold(true)
		nameStyle = nameStyle.Bold(true)
	}
	lead := bar + branchStyle.Render(branch) + idxStyle.Render(right(idx, 2)) + " "
	rest := fit(nameStyle.Render(Name(r)), nameWidth(w)) + " " + fit(st.Style.Render(glyph+" "+st.Word), colState) +
		right(dim.Render(since), colFor) + right(ctx, colCtx) + right(cache, colCache)
	if Layout != 0 {
		return layoutLines(r, st, lead, nameStyle.Render(Name(r)), st.Style.Render(glyph+" "+st.Word), since, bar, stem, now, w)
	}
	if r.Ended.IsZero() {
		rest = gauges(rest, rec, st, now)
	}
	count := func(label string, n int, detail string) Line {
		v := faint.Render("·")
		if n > 0 {
			v = text.Render(strconv.Itoa(n))
			if detail != "" {
				v = text.Render(detail)
			}
		}
		return Line{Text: fit(bar+faint.Render(stem)+"    "+dim.Render(fit(label, 10))+v, w), Session: rec.Session}
	}
	nsh, nsub, subs := shells(rec), 0, ""
	nsub, subs = subagentCounts(rec)
	if !r.Ended.IsZero() {
		nsh, nsub = 0, 0
	}
	return []Line{
		{Text: fit(lead+rest, w), Session: rec.Session},
		count("shells", nsh, ""),
		count("subagents", nsub, subs),
	}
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
		frac := float64(max(left, 0)) / float64(time.Duration(rec.CacheTTL)*time.Millisecond)
		out = append(out, label("cache")+meter(frac, 10, amber)+" "+v)
	}
	if c := rec.Context; c != nil && c.Window > 0 {
		f := float64(c.Tokens) / float64(c.Window)
		out = append(out, label("context")+meter(f, 10, text)+" "+text.Render(fmt.Sprintf("%d%%", int(f*100)))+
			dim.Render(" "+kTokens(c.Tokens)+"/"+kTokens(c.Window)))
	}
	if rec.Model != "" || rec.Version != "" {
		v := text.Render(shortModel(rec.Model)) + dim.Render(" · cc ") + text.Render(rec.Version)
		if rec.Version != "" && newest != "" && rec.Version != newest {
			v += amber.Render(" < " + newest)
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
		case st.Word == "asks" || st.Word == "fail" || st.Word == "lost" || st.Word == "miss":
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

// Gauge colours: the context tint sits behind text, so every text colour keeps 7:1 on it.
const (
	CtxTint  = "#0f1d26" // context used, behind the row
	CtxHigh  = "#2a1a08" // context used past 70 %
	CacheBar = "#808080" // cache left, as an underline, when nothing presses
)

// gauges draws two meters into an agent row without using a cell: the context window's fill as a
// tint behind the row, from the left, and the prompt cache's remaining life as an underline, from
// the left, amber or red when the session needs the person before it runs out.
func gauges(row string, rec record.Record, st Status, now time.Time) string {
	w := ansi.StringWidth(row)
	buf := uv.NewScreenBuffer(w, 1)
	uv.NewStyledString(row).Draw(buf, buf.Bounds())
	tint := 0
	tintColour := lipgloss.Color(CtxTint)
	if c := rec.Context; c != nil && c.Window > 0 {
		f := float64(c.Tokens) / float64(c.Window)
		tint = int(f*float64(w) + 0.5)
		if f >= 0.7 {
			tintColour = lipgloss.Color(CtxHigh)
		}
	}
	under, underColour := 0, lipgloss.Color(CacheBar)
	if left, ok := cacheLeft(rec, now); ok && left > 0 {
		total := time.Duration(rec.CacheTTL) * time.Millisecond
		under = int(float64(left)/float64(total)*float64(w) + 0.5)
		switch {
		case st.Needs && left < time.Minute:
			underColour = lipgloss.Color(Red)
		case st.Needs:
			underColour = lipgloss.Color(Amber)
		}
	}
	for x := 0; x < w; x++ {
		c := buf.CellAt(x, 0)
		if c == nil {
			continue
		}
		if x < tint {
			c.Style.Bg = tintColour
		}
		if x < under {
			c.Style.Underline = uv.UnderlineStyleSingle
			c.Style.UnderlineColor = underColour
		}
	}
	return buf.Render()
}

package tui

import (
	"fmt"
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

// Colours for a dark terminal; Background is the reference they are tested against (7:1, WCAG AAA).
const (
	Background = "#080808"
	Red        = "#ff8787"
	Amber      = "#ffaf00"
	Green      = "#87d787"
	Dim        = "#a8a8a8"
)

var (
	red   = lipgloss.NewStyle().Foreground(lipgloss.Color(Red))
	amber = lipgloss.NewStyle().Foreground(lipgloss.Color(Amber))
	green = lipgloss.NewStyle().Foreground(lipgloss.Color(Green))
	dim   = lipgloss.NewStyle().Foreground(lipgloss.Color(Dim))
	bold  = lipgloss.NewStyle().Bold(true)
	plain = lipgloss.NewStyle()
)

const (
	staleAfter = 12 * time.Second // the mod renews every 5 s
	longCall   = 3 * time.Minute
	ghostFor   = 30 * time.Second // an ended session keeps its row this long
	refresh    = time.Second // times count in seconds; nothing on screen moves faster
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
		if rows[i].Rec.Tmux.Pane != rows[j].Rec.Tmux.Pane {
			return rows[i].Rec.Tmux.Pane < rows[j].Rec.Tmux.Pane
		}
		return rows[i].Rec.Session < rows[j].Rec.Session
	})
}

// dur is a compact elapsed time: 41s, 1m02, 12m, 1h05.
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
	}
	return fmt.Sprintf("%dh%02d", int(d/time.Hour), int(d%time.Hour/time.Minute))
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
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	return strings.Repeat(" ", w-ansi.StringWidth(s)) + s
}

// Name is how a session is called: its pane's tmux-bridge name, its title, or its folder.
func Name(r Row) string {
	switch {
	case r.Pane.Name != "":
		return r.Pane.Name
	case r.Rec.Title != "":
		return r.Rec.Title
	}
	return filepath.Base(r.Rec.Cwd)
}

func stale(r Row, seen map[string]Seen, now time.Time) bool {
	s, ok := seen[r.Rec.Session]
	return r.Ended.IsZero() && ok && now.Sub(s.At) > staleAfter
}

// stateCell is the leading glyph and the state word of a session, coloured by urgency.
func stateCell(r Row, isStale bool, now time.Time) (string, string) {
	switch {
	case !r.Ended.IsZero():
		return dim.Render("░"), dim.Render("ended")
	case isStale:
		return dim.Render("?"), dim.Render("stale")
	}
	switch s := r.Rec.State; s {
	case "blocked":
		return red.Render("!"), red.Render(s)
	case "awaiting":
		return green.Render("◆"), green.Render(s)
	case "unsure":
		return amber.Render("?"), amber.Render(s)
	case "working":
		if r.Rec.Compacting > 0 {
			return amber.Render("●"), amber.Render("compacting")
		}
		return "●", s
	case "background":
		return dim.Render("∙"), dim.Render(s)
	case "waiting":
		return dim.Render("→"), dim.Render(s)
	case "sleeping":
		return dim.Render("☾"), dim.Render(s)
	default:
		return " ", s
	}
}

// needsYou is whether a session is waiting on the person.
func needsYou(r Row, isStale bool) bool {
	s := r.Rec.State
	return r.Ended.IsZero() && !isStale && (s == "blocked" || s == "awaiting" || s == "unsure")
}

// doing says in words what a session is doing, or why it waits: the most telling thing first, then
// a count of the rest.
func doing(r Row, isStale bool, seen Seen, now time.Time) string {
	rec := r.Rec
	switch {
	case !r.Ended.IsZero():
		return dim.Render("ended")
	case isStale:
		return amber.Render("no heartbeat for " + dur(now.Sub(seen.At)) + ": hung or gone")
	}
	var head string
	switch {
	case len(rec.Blocked) > 0:
		b := rec.Blocked[sortedKeys(rec.Blocked)[0]]
		head = red.Bold(true).Render("asks: " + b.Reason)
	case rec.State == "awaiting":
		head = green.Bold(true).Render("done · your turn")
	case rec.State == "unsure":
		head = amber.Bold(true).Render("stopped without saying it was done · check it")
	case rec.Compacting > 0:
		head = amber.Render("compacting the conversation")
	case len(rec.Fg) > 0:
		f := rec.Fg[byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt })[0]]
		head = f.Tool
		if f.Command != "" {
			head += ": " + f.Command
		}
		if age(f.StartedAt, now) > longCall {
			head = amber.Render(head + " (" + dur(age(f.StartedAt, now)) + ")")
		}
	case len(rec.Agents) > 0:
		a := rec.Agents[byStart(rec.Agents, func(a record.Agent) int64 { return a.StartedAt })[0]]
		head = "subagent: " + a.Description
	case rec.Main:
		head = "thinking"
	case rec.State == "waiting":
		head = dim.Render("waiting on " + rec.Peer)
	case len(rec.Background) > 0:
		head = dim.Render("background: " + rec.Background[0].Description)
	case rec.State == "sleeping":
		head = dim.Render("asleep")
		if d, ok := badge.NextWake(rec.Crons, now); ok {
			head = dim.Render("asleep · wakes in " + dur(d))
		}
	}
	var more []string
	if n := len(rec.Fg) - 1; n > 0 && head != "" && len(rec.Blocked) == 0 {
		more = append(more, "+"+strconv.Itoa(n)+" tools")
	}
	if n := len(rec.Agents); n > 0 && (len(rec.Fg) > 0 || len(rec.Blocked) > 0) {
		more = append(more, strconv.Itoa(n)+" subagents")
	} else if n > 1 {
		more = append(more, "+"+strconv.Itoa(n-1)+" subagents")
	}
	if n := len(rec.Background); n > 0 && !(rec.State == "background" && n == 1) {
		more = append(more, strconv.Itoa(n)+" background")
	}
	if len(more) > 0 {
		head += dim.Render("  · " + strings.Join(more, " · "))
	}
	return head
}

// meter is the prompt cache's remaining life as three cells, amber from 80 % used, red once expired.
func meter(rec record.Record, now time.Time) string {
	if rec.LastRequest == 0 || rec.CacheTTL == 0 {
		return dim.Render("   ")
	}
	left := 1 - float64(age(rec.LastRequest, now).Milliseconds())/float64(rec.CacheTTL)
	full := int(left*3 + 0.999)
	full = max(0, min(3, full))
	bar := strings.Repeat("▰", full) + strings.Repeat("▱", 3-full)
	switch badge.CacheLevel(rec, now) {
	case "warn":
		return amber.Render(bar)
	case "over":
		return red.Render(bar)
	}
	return dim.Render(bar)
}

// stateOrder is urgency order, used for roll-ups and for "next needing you".
var stateOrder = []string{"blocked", "awaiting", "unsure", "working", "waiting", "background", "sleeping"}

func counts(rows []Row, now time.Time) string {
	n := map[string]int{}
	for _, r := range rows {
		if r.Ended.IsZero() {
			n[r.Rec.State]++
		}
	}
	var parts []string
	for _, s := range stateOrder {
		if n[s] == 0 {
			continue
		}
		g, _ := stateCell(Row{Rec: record.Record{State: s}}, false, now)
		parts = append(parts, g+strconv.Itoa(n[s]))
	}
	return strings.Join(parts, " ")
}

// lane is one line of a session's work: a label, what it is, and how long it has run.
type lane struct {
	section, label, text, right string
	style                       lipgloss.Style
}

// Sections, in the fixed order the inspector shows them.
var sections = []string{"waiting on you", "main", "foreground", "agents", "background", "wakeups"}

func lanes(rec record.Record, now time.Time) []lane {
	var out []lane
	for _, id := range sortedKeys(rec.Blocked) {
		b := rec.Blocked[id]
		out = append(out, lane{"waiting on you", "!", b.Reason, dur(age(b.At, now)), red})
	}
	if rec.Compacting > 0 {
		out = append(out, lane{"main", "model", "compacting the conversation", dur(age(rec.Compacting, now)), amber})
	} else if rec.Main {
		out = append(out, lane{"main", "model", "thinking", "", plain})
	}
	for _, id := range byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt }) {
		f := rec.Fg[id]
		d := age(f.StartedAt, now)
		st := plain
		if d > longCall {
			st = amber
		}
		text := f.Command
		if text == "" {
			text = "…"
		}
		out = append(out, lane{"foreground", f.Tool, text, dur(d), st})
	}
	for _, id := range byStart(rec.Agents, func(a record.Agent) int64 { return a.StartedAt }) {
		a := rec.Agents[id]
		out = append(out, lane{"agents", a.Type, a.Description, dur(age(a.StartedAt, now)), plain})
	}
	for _, b := range rec.Background {
		text := b.Description
		if text == "" {
			text = b.Command
		}
		out = append(out, lane{"background", b.Type, text, dur(age(b.FirstSeen, now)), plain})
	}
	for _, c := range rec.Crons {
		next := ""
		if d, ok := badge.NextWake([]record.Cron{c}, now); ok {
			next = "in " + dur(d)
		}
		out = append(out, lane{"wakeups", "☾", c.Schedule, next, dim})
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// byStart keeps lanes in the order they began, so a new lane never pushes older ones around.
func byStart[V any](m map[string]V, at func(V) int64) []string {
	keys := sortedKeys(m)
	sort.SliceStable(keys, func(i, j int) bool { return at(m[keys[i]]) < at(m[keys[j]]) })
	return keys
}

// item is one entry of the list: a window heading, a Claude session (two lines), or one of its lanes.
type item struct {
	kind   int
	key    string
	label  string
	rows   []Row // a window's sessions, or the one session
	lane   *lane
	folded bool // a window whose sessions are hidden, or a session whose lanes are
}

const (
	kWindow = iota
	kSession
	kLane
)

func (it item) selectable() bool { return it.kind != kLane }

// tree lays rows out under one heading per tmux window, honouring folds; an open session reserves its
// high-water count of lane lines so its neighbours do not move while its work comes and goes.
func tree(rows []Row, folded map[string]bool, open map[string]int, now time.Time) []item {
	var out []item
	for i := 0; i < len(rows); {
		wk, label := windowOf(rows[i])
		j := i
		for j < len(rows) {
			if k, _ := windowOf(rows[j]); k != wk {
				break
			}
			j++
		}
		out = append(out, item{kind: kWindow, key: wk, label: label, rows: rows[i:j], folded: folded[wk]})
		if !folded[wk] {
			for _, r := range rows[i:j] {
				sk := "s:" + r.Rec.Session
				hw, ok := open[sk]
				out = append(out, item{kind: kSession, key: sk, rows: []Row{r}, folded: !ok})
				if !ok {
					continue
				}
				ls := lanes(r.Rec, now)
				if r.Ended.IsZero() {
					open[sk] = max(hw, len(ls))
				}
				for n := range max(hw, len(ls)) {
					it := item{kind: kLane, key: fmt.Sprintf("%s:%d", sk, n)}
					if n < len(ls) {
						it.lane = &ls[n]
					}
					out = append(out, it)
				}
			}
		}
		i = j
	}
	return out
}

// windowOf is a row's window key and heading, written as tmux names a window: session:index name.
func windowOf(r Row) (string, string) {
	if r.Pane.ID == "" {
		return "w:", "elsewhere"
	}
	return fmt.Sprintf("w:%s:%d", r.Pane.Session, r.Pane.Window), fmt.Sprintf("%s:%d %s", r.Pane.Session, r.Pane.Window, r.Pane.WindowName)
}

// lines draws one item, w cells wide: a session takes two lines, everything else one.
func lines(it item, selected bool, seen map[string]Seen, now time.Time, w int) []string {
	mark := " "
	if selected {
		mark = amber.Render("▌")
	}
	switch it.kind {
	case kWindow:
		fold := "▾"
		if it.folded {
			fold = "▸"
		}
		c := counts(it.rows, now)
		return []string{fit(mark+dim.Render(fold+" "+it.label), w-ansi.StringWidth(c)-1) + " " + c}
	case kLane:
		if it.lane == nil {
			return []string{fit(mark+"   "+dim.Render("│"), w)}
		}
		l := it.lane
		t := right(l.style.Render(l.right), 5)
		return []string{fit(mark+"   "+dim.Render("│ ")+dim.Render(l.label)+" "+l.style.Render(l.text), w-6) + " " + t}
	}
	r := it.rows[0]
	isStale := stale(r, seen, now)
	glyph, _ := stateCell(r, isStale, now)
	name := Name(r)
	switch {
	case needsYou(r, isStale):
		name = bold.Render(name)
	case r.Rec.State != "working" || isStale:
		name = dim.Render(name)
	}
	since := ""
	if r.Rec.Since > 0 {
		since = dur(age(r.Rec.Since, now))
	}
	if !r.Ended.IsZero() {
		since = dur(now.Sub(r.Ended)) + " ago"
	}
	mt := meter(r.Rec, now)
	if isStale || !r.Ended.IsZero() { // its last record no longer says what it is doing
		mt = meter(record.Record{}, now)
	}
	tail := " " + right(dim.Render(since), 5) + " " + mt
	first := fit(mark+glyph+" "+name, w-ansi.StringWidth(tail)) + tail
	return []string{first, fit(mark+"  "+doing(r, isStale, seen[r.Rec.Session], now), w)}
}

// View is everything Render needs.
type View struct {
	Items   []item
	Sel     int // index into Items
	Offset  int // first list line shown
	Seen    map[string]Seen
	Now     time.Time
	W, H    int
	Status  string // comb connection, or "demo"
	Filter  string
	Note    string // a one-off message for the footer
	AllRows []Row
}

// Chrome is the lines Render keeps for itself: two at the top, one at the bottom.
const Chrome = 3

// List draws every item; first is where the selected item's lines begin and n how many it has.
func List(v View, w int) (out []string, first, n int) {
	for i, it := range v.Items {
		ls := lines(it, i == v.Sel, v.Seen, v.Now, w)
		if i == v.Sel {
			first, n = len(out), len(ls)
		}
		out = append(out, ls...)
	}
	return out, first, n
}

// Render draws the whole screen: a header, the list from Offset, and a footer.
func Render(v View) string {
	w, h := max(v.W, 24), max(v.H, 6)
	out := []string{fit(bold.Render("pulse")+" "+counts(v.AllRows, v.Now), w)}
	sub := v.Filter
	if v.Status != "comb live" {
		sub += " · " + v.Status
	}
	out = append(out, fit(dim.Render(sub), w))
	list, _, _ := List(v, w)
	if len(v.Items) == 0 {
		list = []string{dim.Render("no Claude sessions here")}
	}
	for i := range h - Chrome {
		s := ""
		if j := v.Offset + i; j < len(list) {
			s = list[j]
		}
		out = append(out, fit(s, w))
	}
	foot := dim.Render("⏎ jump  n next  f filter  ←→ fold")
	if v.Note != "" {
		foot = amber.Render(v.Note)
	}
	return strings.Join(append(out, fit(foot, w)), "\n")
}

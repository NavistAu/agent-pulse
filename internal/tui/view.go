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
	spin       = 200 * time.Millisecond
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
			return amber.Render(badge.Spinner("main", now, spin)), amber.Render("compacting")
		}
		return badge.Spinner("main", now, spin), s
	case "background":
		return badge.Spinner("bg", now, 2*spin), s
	case "sleeping":
		return dim.Render("☾"), dim.Render(s)
	default:
		return " ", s
	}
}

// laneCells is the fixed-width activity block: main, foreground, agents, background.
func laneCells(rec record.Record, now time.Time) string {
	cell := func(on bool, s string, w int) string {
		if !on {
			return fit(dim.Render("·"), w)
		}
		return fit(s, w)
	}
	n := func(glyph string, k int) string {
		if k > 1 {
			return glyph + strconv.Itoa(k)
		}
		return glyph
	}
	return cell(rec.Main || rec.Compacting > 0, badge.Spinner("main", now, spin), 2) +
		cell(len(rec.Fg) > 0, n(badge.Spinner("fg", now, spin), len(rec.Fg)), 4) +
		cell(len(rec.Agents) > 0, n(badge.Spinner("agent", now, spin), len(rec.Agents)), 4) +
		cell(len(rec.Background) > 0, badge.Spinner("bg", now, 2*spin)+strconv.Itoa(len(rec.Background)), 4)
}

// meter is the prompt cache's remaining life as five cells, amber from 80 % used, red once expired.
func meter(rec record.Record, now time.Time) string {
	if rec.LastRequest == 0 || rec.CacheTTL == 0 {
		return dim.Render("     ")
	}
	left := 1 - float64(age(rec.LastRequest, now).Milliseconds())/float64(rec.CacheTTL)
	full := int(left*5 + 0.999)
	full = max(0, min(5, full))
	bar := strings.Repeat("▰", full) + strings.Repeat("▱", 5-full)
	switch badge.CacheLevel(rec, now) {
	case "warn":
		return amber.Render(bar)
	case "over":
		return red.Render(bar)
	}
	return dim.Render(bar)
}

// stateOrder is urgency order, used for roll-ups and for "next needing you".
var stateOrder = []string{"blocked", "awaiting", "unsure", "working", "background", "sleeping"}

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
		parts = append(parts, g+" "+strconv.Itoa(n[s]))
	}
	return strings.Join(parts, "  ")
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
		out = append(out, lane{"main", badge.Spinner("main", now, spin), "compacting the conversation", dur(age(rec.Compacting, now)), amber})
	} else if rec.Main {
		out = append(out, lane{"main", badge.Spinner("main", now, spin), "thinking", "", plain})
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

// item is one line of the table: a tmux session, a window, a Claude session, or one of its lanes.
type item struct {
	kind  int
	key   string
	depth int
	label string
	rows   []Row // a group's sessions, or the one session
	lane   *lane
	folded bool // a group or window whose sessions are hidden, or a session whose lanes are
}

const (
	kGroup = iota
	kWindow
	kSession
	kLane
)

func (it item) selectable() bool { return it.kind != kLane }

// tree lays rows out as the table's lines, honouring folds; an open session reserves its high-water
// count of lane lines so its neighbours do not move while its work comes and goes.
func tree(rows []Row, folded map[string]bool, open map[string]int, now time.Time) []item {
	var out []item
	for i := 0; i < len(rows); {
		g := rows[i].Pane.Session
		if rows[i].Pane.ID == "" {
			g = ""
		}
		j := i
		for j < len(rows) && groupOf(rows[j]) == g {
			j++
		}
		label := g
		if g == "" {
			label = "elsewhere"
		}
		gk := "g:" + g
		out = append(out, item{kind: kGroup, key: gk, label: label, rows: rows[i:j], folded: folded[gk]})
		if !folded[gk] {
			for k := i; k < j; {
				w := rows[k].Pane.Window
				l := k
				for l < j && rows[l].Pane.Window == w {
					l++
				}
				depth := 1
				if g != "" {
					wk := fmt.Sprintf("w:%s:%d", g, w)
					out = append(out, item{kind: kWindow, key: wk, depth: 1,
						label: fmt.Sprintf("%d %s", w, rows[k].Pane.WindowName), rows: rows[k:l], folded: folded[wk]})
					depth = 2
					if folded[wk] {
						k = l
						continue
					}
				}
				for _, r := range rows[k:l] {
					sk := "s:" + r.Rec.Session
					hw, ok := open[sk]
					out = append(out, item{kind: kSession, key: sk, depth: depth, rows: []Row{r}, folded: !ok})
					if ok {
						ls := lanes(r.Rec, now)
						if r.Ended.IsZero() {
							open[sk] = max(hw, len(ls))
						}
						for n := range max(hw, len(ls)) {
							it := item{kind: kLane, key: fmt.Sprintf("%s:%d", sk, n), depth: depth + 1}
							if n < len(ls) {
								it.lane = &ls[n]
							}
							out = append(out, it)
						}
					}
				}
				k = l
			}
		}
		i = j
	}
	return out
}

func groupOf(r Row) string {
	if r.Pane.ID == "" {
		return ""
	}
	return r.Pane.Session
}

// line draws one table line w cells wide.
func line(it item, selected bool, seen map[string]Seen, now time.Time, w int) string {
	mark := " "
	if selected {
		mark = amber.Render("▌")
	}
	indent := strings.Repeat("  ", it.depth)
	switch it.kind {
	case kGroup, kWindow:
		fold := "▾"
		if it.folded {
			fold = "▸"
		}
		head := fold + " " + it.label
		if it.kind == kGroup {
			head = bold.Render(head)
		}
		left := mark + indent + head
		c := counts(it.rows, now)
		return fit(left, w-ansi.StringWidth(c)-1) + " " + c
	case kLane:
		if it.lane == nil {
			return fit(mark+indent+dim.Render("│"), w)
		}
		l := it.lane
		body := dim.Render("│ ") + fit(l.label, 10) + " " + l.style.Render(l.text)
		return fit(mark+indent+body, w-7) + " " + right(l.style.Render(l.right), 6)
	}
	r := it.rows[0]
	isStale := stale(r, seen, now)
	glyph, word := stateCell(r, isStale, now)
	name := Name(r)
	if selected {
		name = bold.Render(name)
	}
	since := ""
	if r.Rec.Since > 0 {
		since = dur(age(r.Rec.Since, now))
	}
	if !r.Ended.IsZero() {
		since = dur(now.Sub(r.Ended))
	}
	where := filepath.Base(r.Rec.Cwd)
	if r.Rec.Branch != "" {
		where += " · " + r.Rec.Branch
	}
	lc, mt := laneCells(r.Rec, now), meter(r.Rec, now)
	if isStale || !r.Ended.IsZero() { // its last record no longer says what it is doing
		lc, mt = laneCells(record.Record{}, now), meter(record.Record{}, now)
	}
	cells := mark + indent + glyph + " " + fit(name, 14) + " " + lc + " " +
		fit(word, 10) + right(since, 5) + "  " + mt + "  "
	return fit(cells+dim.Render(where), w)
}

// inspect is the right-hand panel's lines for the selected item.
func inspect(it *item, seen map[string]Seen, now time.Time, w int) (string, []string) {
	if it == nil {
		return "nothing selected", nil
	}
	if it.kind == kGroup || it.kind == kWindow {
		var out []string
		out = append(out, counts(it.rows, now), "")
		out = append(out, bold.Render("needs you"))
		found := false
		for _, r := range it.rows {
			if r.Ended.IsZero() && (r.Rec.State == "blocked" || r.Rec.State == "awaiting" || r.Rec.State == "unsure") {
				g, word := stateCell(r, false, now)
				out = append(out, fit("  "+g+" "+fit(Name(r), 16)+" "+word, w-7)+" "+right(dur(age(r.Rec.Since, now)), 6))
				found = true
			}
		}
		if !found {
			out = append(out, dim.Render("  —"))
		}
		label := it.label
		if label == "" {
			label = "elsewhere"
		}
		return label, out
	}
	r := it.rows[0]
	rec := r.Rec
	isStale := stale(r, seen, now)
	_, word := stateCell(r, isStale, now)
	head := word + " " + dim.Render(dur(age(rec.Since, now)))
	if !r.Ended.IsZero() {
		head = dim.Render("ended " + dur(now.Sub(r.Ended)) + " ago · last seen " + rec.State)
	}
	where := strings.Replace(rec.Cwd, homeDir, "~", 1)
	if rec.Branch != "" {
		where += " · " + rec.Branch
	}
	id := rec.Session
	if len(id) > 8 {
		id = id[:8]
	}
	cache := dim.Render("cache —")
	if rec.LastRequest > 0 && rec.CacheTTL > 0 {
		used := age(rec.LastRequest, now)
		left := time.Duration(rec.CacheTTL)*time.Millisecond - used
		tail := dur(left) + " left"
		if left <= 0 {
			tail = red.Render("expired")
		}
		cache = "cache " + meter(rec, now) + "  " + dim.Render("last call "+dur(used)+" ago · ") + tail
	}
	out := []string{head, dim.Render(where + " · " + rec.Tmux.Pane + " · " + id), cache}
	if isStale {
		out = append(out, amber.Render("no heartbeat for "+dur(now.Sub(seen[rec.Session].At))+": hung or gone"))
	}
	ls := lanes(rec, now)
	for _, sec := range sections {
		out = append(out, "")
		h := bold.Render(sec)
		if sec == "waiting on you" && len(rec.Blocked) > 0 {
			h = red.Bold(true).Render(sec)
		}
		out = append(out, h)
		n := 0
		for _, l := range ls {
			if l.section != sec {
				continue
			}
			n++
			out = append(out, fit("  "+fit(l.label, 10)+" "+l.style.Render(l.text), w-7)+" "+right(l.style.Render(l.right), 6))
		}
		if n == 0 {
			out = append(out, dim.Render("  —"))
		}
	}
	return Name(r), out
}

var homeDir, _ = os.UserHomeDir()

// box frames lines in a w×h border with a title; extra lines are cut, the last shown as "…".
func box(title string, lines []string, w, h int) []string {
	inner := w - 2
	t := " " + title + " "
	if ansi.StringWidth(t) > inner-2 {
		t = ansi.Truncate(t, inner-2, "…")
	}
	out := []string{dim.Render("┌─") + bold.Render(t) + dim.Render(strings.Repeat("─", max(0, inner-1-ansi.StringWidth(t)))+"┐")}
	for i := range h - 2 {
		s := ""
		if i < len(lines) {
			s = lines[i]
		}
		if i == h-3 && len(lines) > h-2 {
			s = dim.Render("…")
		}
		out = append(out, dim.Render("│")+" "+fit(s, inner-2)+" "+dim.Render("│"))
	}
	return append(out, dim.Render("└"+strings.Repeat("─", inner)+"┘"))
}

// View is everything Render needs.
type View struct {
	Items   []item
	Sel     int // index into Items
	Offset  int // first table line shown
	Seen    map[string]Seen
	Now     time.Time
	W, H    int
	Status  string // comb connection, or "demo"
	Note    string // a one-off message for the footer
	AllRows []Row
}

// TableHeight is how many item lines fit in the table at this size.
func TableHeight(w, h int) int {
	if w >= wide {
		return max(1, h-4)
	}
	return max(1, h-4-inspectorRows)
}

const (
	wide          = 120 // from this width the inspector sits beside the table
	inspectorRows = 14
)

// Render draws the whole screen.
func Render(v View) string {
	w, h := max(v.W, 60), max(v.H, 12)
	head := bold.Render(" pulse ") + "  " + counts(v.AllRows, v.Now)
	stat := dim.Render(v.Status + " · " + v.Now.Format("15:04:05") + " ")
	lines := []string{fit(head, w-ansi.StringWidth(stat)) + stat}

	tw := w
	if w >= wide {
		tw = w * 3 / 5
	}
	th := TableHeight(w, h) + 2
	var tl []string
	if len(v.Items) == 0 {
		tl = []string{dim.Render("no Claude sessions on this tmux server")}
	}
	for i := v.Offset; i < len(v.Items) && i < v.Offset+th-2; i++ {
		tl = append(tl, line(v.Items[i], i == v.Sel, v.Seen, v.Now, tw-4))
	}
	table := box(fmt.Sprintf("sessions %d", len(v.AllRows)), tl, tw, th)

	var sel *item
	if v.Sel >= 0 && v.Sel < len(v.Items) {
		sel = &v.Items[v.Sel]
	}
	if w >= wide {
		title, il := inspect(sel, v.Seen, v.Now, w-tw-4)
		insp := box(title, il, w-tw, th)
		for i := range table {
			lines = append(lines, table[i]+insp[i])
		}
	} else {
		title, il := inspect(sel, v.Seen, v.Now, w-4)
		lines = append(lines, table...)
		lines = append(lines, box(title, il, w, inspectorRows)...)
	}

	keys := "↑↓ move  ←→ fold  enter jump  n next needing you  q quit"
	if sel != nil && sel.kind == kSession {
		keys = "↑↓ move  → lanes  ← close  enter jump  n next needing you  q quit"
	}
	foot := dim.Render(" " + keys)
	if v.Note != "" {
		foot = " " + amber.Render(v.Note)
	}
	lines = append(lines, fit(foot, w))
	return strings.Join(lines, "\n")
}

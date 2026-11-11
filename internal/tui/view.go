package tui

import (
	"fmt"
	"path/filepath"
	"sort"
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
)

const (
	staleAfter = 12 * time.Second // the mod renews every 5 s
	longCall   = 3 * time.Minute
)

// Row is one Claude session and the pane it runs in (zero Pane when the pane is not on this server).
type Row struct {
	Rec  record.Record
	Pane tmux.Pane
}

// Seen is when a session's seq last changed, to spot a writer that stopped renewing.
type Seen struct {
	Seq int64
	At  time.Time
}

func Rows(recs []record.Record, panes map[string]tmux.Pane) []Row {
	rows := make([]Row, 0, len(recs))
	for _, r := range recs {
		rows = append(rows, Row{Rec: r, Pane: panes[r.Tmux.Pane]})
	}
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
		return rows[i].Rec.Tmux.Pane < rows[j].Rec.Tmux.Pane
	})
	return rows
}

func duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

func age(ms int64, now time.Time) time.Duration { return now.Sub(time.UnixMilli(ms)) }

// lane is one indented line: a label, a description cut to fit, and a right-aligned time.
func lane(label, text, right string, width int, style *lipgloss.Style) string {
	const indent = 9
	room := width - indent - 8 - len(right) - 1
	if room < 10 {
		room = 10
	}
	text = ansi.Truncate(text, room, "…")
	pad := width - indent - 8 - ansi.StringWidth(text) - ansi.StringWidth(right)
	if pad < 1 {
		pad = 1
	}
	line := fmt.Sprintf("%-8s%s%s%s", label, text, strings.Repeat(" ", pad), right)
	if style != nil {
		line = style.Render(line)
	}
	return strings.Repeat(" ", indent) + line
}

func sessionLine(r Row, seen Seen, now time.Time, selected bool) string {
	rec := r.Rec
	name := filepath.Base(rec.Cwd)
	if rec.Branch != "" {
		name += " (" + rec.Branch + ")"
	}
	state := rec.State
	switch {
	case now.Sub(seen.At) > staleAfter:
		state = dim.Render("stale")
	case rec.State == "blocked":
		state = red.Render(state)
	case rec.State == "awaiting":
		state = green.Render(state)
	}
	cache := ""
	if rec.LastRequest > 0 && rec.CacheTTL > 0 {
		cache = fmt.Sprintf("cache %s / %s", duration(age(rec.LastRequest, now)), duration(time.Duration(rec.CacheTTL)*time.Millisecond))
		switch badge.CacheLevel(rec, now) {
		case "ok":
			cache = dim.Render(cache)
		case "warn":
			cache = amber.Render(cache)
		default:
			cache = red.Render(cache)
		}
	}
	marker := "  "
	if selected {
		marker = "▌ "
	}
	return fmt.Sprintf("  %s%s  %s  %s   %s   %s", marker, rec.Tmux.Pane, name, badge.Badge(rec, now), state, cache)
}

func lanes(rec record.Record, now time.Time, width int) []string {
	var out []string
	if rec.Main {
		out = append(out, lane("main", "thinking", "", width, nil))
	}
	for _, id := range sortedKeys(rec.Fg) {
		f := rec.Fg[id]
		d := age(f.StartedAt, now)
		text := f.Command
		if text == "" {
			text = "…"
		}
		var st *lipgloss.Style
		if d > longCall {
			st = &amber
		}
		out = append(out, lane(f.Tool, text, duration(d), width, st))
	}
	for _, id := range sortedKeys(rec.Agents) {
		a := rec.Agents[id]
		out = append(out, lane("agent", a.Type+" · "+a.Description, duration(age(a.StartedAt, now)), width, nil))
	}
	for _, b := range rec.Background {
		out = append(out, lane("bg", b.Type+" · "+b.Description, duration(age(b.FirstSeen, now)), width, nil))
	}
	for _, c := range rec.Crons {
		next := ""
		if d, ok := badge.NextWake([]record.Cron{c}, now); ok {
			next = "next " + badge.Minutes(d+time.Minute-time.Nanosecond)
		}
		out = append(out, lane("cron", c.Schedule, next, width, nil))
	}
	for _, id := range sortedKeys(rec.Blocked) {
		b := rec.Blocked[id]
		out = append(out, lane("!", b.Reason, duration(age(b.At, now)), width, &red))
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

// Render draws the whole popup: rows in Rows order, cursor on rows[cursor].
func Render(rows []Row, seen map[string]Seen, now time.Time, cursor, width int) string {
	var b strings.Builder
	head := fmt.Sprintf("pulse · %d sessions", len(rows))
	keys := "↑↓ move · enter jump · q quit"
	b.WriteString(head + strings.Repeat(" ", max(1, width-len([]rune(head))-len([]rune(keys)))) + dim.Render(keys) + "\n")
	if len(rows) == 0 {
		b.WriteString(dim.Render("no Claude sessions on this tmux server") + "\n")
	}
	group, window := "\x00", -1
	for i, r := range rows {
		g := r.Pane.Session
		if r.Pane.ID == "" {
			g = "(unknown pane)"
		}
		if g != group {
			group, window = g, -1
			b.WriteString(g + "\n")
		}
		if r.Pane.ID != "" && r.Pane.Window != window {
			window = r.Pane.Window
			fmt.Fprintf(&b, "  %d %s\n", r.Pane.Window, r.Pane.WindowName)
		}
		b.WriteString(sessionLine(r, seen[r.Rec.Session], now, i == cursor) + "\n")
		for _, l := range lanes(r.Rec, now, width) {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

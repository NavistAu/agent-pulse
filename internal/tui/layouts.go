package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"pulse/internal/record"
)

// Layout picks how an agent's three lines are drawn, cycled with v while the person compares them.
// shortcut: package state set by the model; becomes a field once one layout is chosen.
var Layout = 1 // columns

// Layouts names them, for the header.
var Layouts = []string{"tint", "columns", "lines", "gauge"}

// BurnOf gives a session's dollars-per-minute readings, set by the model.
var BurnOf = func(string) []float64 { return nil }

// layoutLines draws an agent in one of the alternative layouts: a first line of name, state and time,
// then two lines that differ by layout.
func layoutLines(r Row, st Status, lead, name, state, since, bar, stem string, now time.Time, w int) []Line {
	rec := r.Rec
	nw := w - colLead - 1 - colState - colFor
	first := lead + fit(name, nw) + " " + fit(state, colState) + right(dim.Render(since), colFor)
	in := bar + faint.Render(stem) + "   " // the indent of lines 2 and 3
	room := w - ansi.StringWidth(in)
	ended := !r.Ended.IsZero()
	var two, three string
	switch Layouts[Layout] {
	case "columns":
		// Left: what runs (line 2 counts and models, line 3 subagent types). Right: two bars of one
		// length, read by their units alone (% is context, m:ss is cache), so no labels.
		gw := min(16, room/2)
		lw := room - gw - 2
		ns, _ := subagentCounts(rec)
		left2 := faint.Render("◐ ·")
		if n := shells(rec); n > 0 && !ended {
			left2 = text.Render(fmt.Sprintf("◐ %d", n))
		}
		if ns > 0 && !ended {
			left2 += "  " + text.Render(fmt.Sprintf("⣾ %d", ns)) + " " + dim.Render(modelCounts(rec))
		} else {
			left2 += "  " + faint.Render("⣾ ·")
		}
		left3 := ""
		if !ended {
			left3 = dim.Render(typeCounts(rec))
		}
		two = fit(left2, lw) + faint.Render(" │") + ctxBar(rec, gw, ended)
		three = fit(left3, lw) + faint.Render(" │") + cacheBar(rec, st, now, gw, ended)
	case "lines":
		two = workText(rec, ended)
		if st.Needs {
			two = st.Style.Render(st.Detail)
		}
		half := room / 2
		three = ctxGauge(rec, half-1, ended) + "  " + cacheGauge(rec, st, now, room-half-1, ended)
		if b := BurnOf(rec.Session); len(b) > 1 && !ended {
			spark := " " + amber.Render(sparkline(b[max(0, len(b)-6):]))
			three = fit(three, room-ansi.StringWidth(spark)) + spark
		}
	case "gauge":
		two = workText(rec, ended)
		if st.Needs {
			two = st.Style.Render(st.Detail)
		}
		three = stacked(rec, st, now, room, ended)
	}
	return []Line{
		{Text: fit(first, w), Session: rec.Session},
		{Text: fit(in+two, w), Session: rec.Session},
		{Text: fit(in+three, w), Session: rec.Session},
	}
}

func countText(label string, n int, detail string, ended bool) string {
	if n == 0 || ended {
		return dim.Render(label+" ") + faint.Render("·")
	}
	v := strconv.Itoa(n)
	if detail != "" {
		v = detail
	}
	return dim.Render(label+" ") + text.Render(v)
}

// workText is "◐ 2 shells  ⣾ 3 subs 2 sonnet 1 fable", each kind in the glyph of its spinner.
func workText(rec record.Record, ended bool) string {
	ns := shells(rec)
	nsub, subs := subagentCounts(rec)
	if ended {
		ns, nsub = 0, 0
	}
	part := func(glyph string, n int, label, detail string) string {
		if n == 0 {
			return faint.Render(glyph + " · " + label)
		}
		s := text.Render(fmt.Sprintf("%s %d %s", glyph, n, label))
		if detail != "" {
			s += dim.Render(" " + detail)
		}
		return s
	}
	return part("◐", ns, "shells", "") + "  " + part("⣾", nsub, "subs", subs)
}

func ctxFrac(rec record.Record) (float64, bool) {
	if c := rec.Context; c != nil && c.Window > 0 && c.Tokens > 0 {
		return float64(c.Tokens) / float64(c.Window), true
	}
	return 0, false
}

func ctxStyle(f float64) lipgloss.Style {
	switch {
	case f >= 0.9:
		return red
	case f >= 0.7:
		return amber
	}
	return text
}

// ctxGauge is "ctx ━━━━──── 38%" in w cells.
func ctxGauge(rec record.Record, w int, ended bool) string {
	f, ok := ctxFrac(rec)
	if !ok || ended {
		return fit(dim.Render("ctx ")+faint.Render("·"), w)
	}
	v := fmt.Sprintf(" %d%%", int(f*100))
	return dim.Render("ctx ") + meter(f, max(1, w-4-len(v)), ctxStyle(f)) + ctxStyle(f).Render(v)
}

func cacheStyle(st Status, left time.Duration) lipgloss.Style {
	switch {
	case st.Needs && left < time.Minute:
		return red
	case st.Needs:
		return amber
	}
	return dim
}

// cacheGauge is "cache ━━━━━─ 52:10" in w cells.
func cacheGauge(rec record.Record, st Status, now time.Time, w int, ended bool) string {
	left, ok := cacheLeft(rec, now)
	if !ok || ended {
		return fit(dim.Render("cache ")+faint.Render("·"), w)
	}
	if left <= 0 {
		return fit(dim.Render("cache ")+red.Render("cold"), w)
	}
	v := " " + clock(left)
	f := float64(left) / float64(time.Duration(rec.CacheTTL)*time.Millisecond)
	return dim.Render("cache ") + meter(f, max(1, w-6-len(v)), cacheStyle(st, left)) + cacheStyle(st, left).Render(v)
}

// stacked is one row of ▀ cells: the top half filled to the context used, the bottom half to the
// cache left, so both read as bars in a single line.
func stacked(rec record.Record, st Status, now time.Time, w int, ended bool) string {
	if ended {
		return ""
	}
	f, _ := ctxFrac(rec)
	top := int(f*float64(w) + 0.5)
	bottom := 0
	left, ok := cacheLeft(rec, now)
	if ok && left > 0 {
		bottom = int(float64(left)/float64(time.Duration(rec.CacheTTL)*time.Millisecond)*float64(w) + 0.5)
	}
	topColour, bottomColour := lipgloss.Color(Text), lipgloss.Color(Dim)
	if f >= 0.7 {
		topColour = lipgloss.Color(Amber)
	}
	if st.Needs && ok {
		bottomColour = lipgloss.Color(Amber)
		if left < time.Minute {
			bottomColour = lipgloss.Color(Red)
		}
	}
	empty := lipgloss.Color(Faint)
	var b strings.Builder
	for x := range w {
		c := lipgloss.NewStyle().Foreground(empty).Background(lipgloss.Color("#1c1c1c"))
		if x < top {
			c = c.Foreground(topColour)
		}
		if x < bottom {
			c = c.Background(bottomColour)
		}
		b.WriteString(c.Render("▀"))
	}
	return b.String()
}

// counted is "sonnet 2 fable 1": n per key, most first.
func counted(n map[string]int) string {
	keys := sortedKeys(n)
	sort.SliceStable(keys, func(i, j int) bool { return n[keys[i]] > n[keys[j]] })
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+" "+strconv.Itoa(n[k]))
	}
	return strings.Join(parts, " ")
}

func modelCounts(rec record.Record) string {
	n := map[string]int{}
	for _, s := range rec.Subagents {
		n[shortModel(s.Model)]++
	}
	return counted(n)
}

// typeCounts is "Explore 2 Plan 1": running subagents by type.
func typeCounts(rec record.Record) string {
	n := map[string]int{}
	for _, s := range rec.Subagents {
		n[s.Type]++
	}
	if len(n) == 0 {
		for _, a := range rec.Agents {
			n[a.Type]++
		}
	}
	return counted(n)
}

// ctxBar is a bar and "45%" in w cells; cacheBar a bar and "52:10" (or "cold"). Same bar length.
func ctxBar(rec record.Record, w int, ended bool) string {
	f, ok := ctxFrac(rec)
	if !ok || ended {
		return " " + right(faint.Render("·"), w-1)
	}
	return " " + meter(f, w-6, ctxStyle(f)) + right(ctxStyle(f).Render(fmt.Sprintf("%d%%", int(f*100))), 5)
}

func cacheBar(rec record.Record, st Status, now time.Time, w int, ended bool) string {
	left, ok := cacheLeft(rec, now)
	switch {
	case !ok || ended:
		return " " + right(faint.Render("·"), w-1)
	case left <= 0:
		return " " + meter(0, w-6, dim) + right(red.Render("cold"), 5)
	}
	f := float64(left) / float64(time.Duration(rec.CacheTTL)*time.Millisecond)
	v := clock(left)
	if left >= 10*time.Minute {
		v = dur(left)
	}
	return " " + meter(f, w-6, cacheStyle(st, left)) + right(cacheStyle(st, left).Render(v), 5)
}

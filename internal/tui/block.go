package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"pulse/internal/record"
)

// Line is one screen line of the list and the session it belongs to ("" for none), for clicks.
type Line struct {
	Text    string
	Session string
}

// BurnOf gives a session's dollars-per-minute readings and Newest the newest Claude Code version any
// session runs; the model sets both before drawing.
var (
	BurnOf = func(string) []float64 { return nil }
	Newest = ""
)

// Backgrounds: the window you are in is tinted, the agent in your pane more; bars sit on BarEmpty.
// Every text colour keeps 7:1 on all three.
const (
	HereWindow = "#121212"
	HerePane   = "#1c1c1c"
	BarEmpty   = "#262626"
)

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

// shade puts a background behind a whole line, keeping the cells that already have one.
func shade(line, bg string) string {
	if bg == "" {
		return line
	}
	w := ansi.StringWidth(line)
	buf := uv.NewScreenBuffer(w, 1)
	uv.NewStyledString(line).Draw(buf, buf.Bounds())
	for x := 0; x < w; x++ {
		if c := buf.CellAt(x, 0); c != nil && c.Style.Bg == nil {
			c.Style.Bg = lipgloss.Color(bg)
		}
	}
	return buf.Render()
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
	here := ""
	if p.WindowActive && p.ID != "" {
		here = HereWindow
	}
	bar := barStyle.Render("▌")
	label := fmt.Sprintf("%d %s", p.Window, p.WindowName)
	if multi {
		label = p.Session + ":" + label
	}
	if p.ID == "" {
		label = "elsewhere"
	}
	out := []Line{{Text: shade(fit(bar+nameStyle.Render(label), w), here)}}
	for k, r := range rows {
		bg := here
		if r.Pane.Active && here != "" {
			bg = HerePane
		}
		for _, l := range agentLines(r, k == len(rows)-1, bar, nameColour, idle, seen, now, sel == r.Rec.Session, w) {
			l.Text = shade(l.Text, bg)
			out = append(out, l)
		}
	}
	return out
}

// Segment widths on an agent's first line. Like a meter's segment display, each piece of
// information always sits in its own place, shown dim at zero rather than left out.
const (
	segShells = 4 // terminal glyph, space, count
	segSubs   = 7 // robot glyph, space, five model letters (or a count)
	segTime   = 4
	segState  = 5
)

// agentLines draws one agent in three lines, under its window's tree:
//
//	├⠴ claude         ⌨ 1 ⚙ SSF   54s tools
//	│  59m ━━━━━━━━━━━━━━━━━━━━━━━━━━━━ 45%
//	│  Bash: go test ./...
//
// Line 1: the state (the one spinner while any of its work runs, a still glyph otherwise), the name
// in its window's colour, shells, subagents by model, the time in the state and the state's word.
// Line 2: the cache left, draining from the middle to the left, and the context used, growing from
// the middle to the right, their figures at the far ends; then how far its Claude Code is behind.
// Line 3: what the other lines cannot say: the request it waits on, the command it runs, what it
// waits for; otherwise the session's title.
func agentLines(r Row, last bool, bar, nameColour string, idle bool, seen map[string]Seen, now time.Time, selected bool, w int) []Line {
	rec := r.Rec
	st := Classify(r, seen, now)
	ended := !r.Ended.IsZero()
	branch, stem := "├", "│"
	if last {
		branch, stem = "└", " "
	}
	treeStyle := faint
	if selected {
		treeStyle = amber.Bold(true)
		branch, stem = "▶", "┃"
		if last {
			stem = "┃"
		}
	}
	glyph := st.Style.Render(st.Glyph)
	if st.Spin != nil {
		glyph = st.Style.Render(spinner(mainFrames, now))
	}
	nameStyle := fg(nameColour)
	switch {
	case st.Needs:
		nameStyle = nameStyle.Bold(true)
	case st.Idle || idle:
		nameStyle = dim
	}
	since := ""
	if rec.Since > 0 {
		since = dur(age(rec.Since, now))
	}
	if ended {
		since = dur(now.Sub(r.Ended))
	}
	head := bar + treeStyle.Render(branch) + glyph + " "
	segs := " " + shellSeg(rec, ended) + " " + subSeg(rec, ended) + " " + right(dim.Render(since), segTime) + " " +
		fit(st.Style.Render(st.Word), segState)
	nw := w - ansi.StringWidth(head) - ansi.StringWidth(segs)
	first := head + fit(nameStyle.Render(Name(r)), nw) + segs

	in := bar + treeStyle.Render(stem)
	second := in + burnGlyph(rec.Session) + " "
	if !ended {
		mark := ""
		if b := behind(rec.Version); b > 0 {
			mark = amber.Render(fmt.Sprintf(" ↑%d", b))
		}
		room := w - ansi.StringWidth(second) - ansi.StringWidth(mark)
		half := room / 2
		second += cacheBar(rec, st, now, half) + ctxBar(rec, room-half) + mark
	}
	third := in + "  " + message(r, st)
	return []Line{
		{Text: fit(first, w), Session: rec.Session},
		{Text: fit(second, w), Session: rec.Session},
		{Text: fit(third, w), Session: rec.Session},
	}
}

// Models by letter and colour (7:1 on Background).
var (
	modelColour = map[string]string{"fable": "#ff87d7", "opus": "#d787ff", "sonnet": "#5fafff", "haiku": "#5fffaf", "default": Dim}
	modelLetter = map[string]string{"fable": "F", "opus": "O", "sonnet": "S", "haiku": "H", "default": "·"}
)

const (
	shellGlyph = ""          // nf-oct-terminal
	agentGlyph = "\U000f06a9" // nf-md-robot
)

func shellSeg(rec record.Record, ended bool) string {
	n := shells(rec)
	if ended {
		n = 0
	}
	if n == 0 {
		return fit(faint.Render(shellGlyph+" 0"), segShells)
	}
	return fit(dim.Render(shellGlyph+" ")+text.Render(strconv.Itoa(n)), segShells)
}

// subSeg is a robot and one letter per running subagent, by model (H S F O); past five, the count and
// the most common model's letter.
func subSeg(rec record.Record, ended bool) string {
	var models []string
	for _, id := range byStart(rec.Subagents, func(s record.Sub) int64 { return s.StartedAt }) {
		m := rec.Subagents[id].Model
		if m == "" { // no model asked for: most agent definitions inherit the session's
			m = rec.Model
		}
		models = append(models, shortModel(m))
	}
	if len(models) == 0 {
		for range rec.Agents {
			models = append(models, shortModel(rec.Model))
		}
	}
	if ended || len(models) == 0 {
		return fit(faint.Render(agentGlyph+" 0"), segSubs)
	}
	var b strings.Builder
	if len(models) <= segSubs-2 {
		for _, m := range models {
			b.WriteString(fg(modelColour[m]).Render(modelLetter[m]))
		}
	} else {
		n := map[string]int{}
		top := ""
		for _, m := range models {
			n[m]++
			if n[m] > n[top] {
				top = m
			}
		}
		b.WriteString(text.Render(strconv.Itoa(len(models))) + fg(modelColour[top]).Render(modelLetter[top]))
	}
	return fit(dim.Render(agentGlyph+" ")+b.String(), segSubs)
}

// message is line 3: what lines 1 and 2 cannot say, else the session's title.
func message(r Row, st Status) string {
	rec := r.Rec
	say := func(s string) string { return st.Style.Render(s) }
	switch st.Word {
	case "asks":
		return say("wants " + strings.TrimPrefix(strings.TrimPrefix(st.Detail, "asks: "), "permission: "))
	case "tools", "stuck":
		if len(rec.Fg) > 0 {
			f := rec.Fg[byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt })[0]]
			s := f.Tool
			if f.Command != "" {
				s += ": " + f.Command
			}
			return dim.Render(s)
		}
	case "waits", "miss":
		return say(strings.Replace(st.Detail, "; the cache", " · cache", 1))
	case "fail", "lost", "peer", "loop", "check":
		return say(st.Detail)
	}
	return faint.Render(rec.Title)
}

// burnGlyph is one block whose height is the agent's spend rate now: a glance at who is burning.
func burnGlyph(id string) string {
	b := BurnOf(id)
	if len(b) == 0 || b[len(b)-1] <= 0 {
		return " "
	}
	v := b[len(b)-1]
	blocks := []rune("▁▂▃▄▅▆▇█")
	i := max(0, min(len(blocks)-1, int(v/burnScale*float64(len(blocks)-1))))
	s := dim
	if v > burnScale/2 {
		s = amber
	}
	return s.Render(string(blocks[i]))
}

const burnScale = 1.0 // dollars a minute that fills the burn glyph

// behind is how many patch releases a version trails the newest seen ("2.1.322" vs "2.1.325": 3).
func behind(v string) int {
	if v == "" || Newest == "" || !newer(Newest, v) {
		return 0
	}
	a, b := strings.Split(v, "."), strings.Split(Newest, ".")
	if len(a) == 3 && len(b) == 3 && a[0] == b[0] && a[1] == b[1] {
		x, _ := strconv.Atoi(a[2])
		y, _ := strconv.Atoi(b[2])
		return y - x
	}
	return 1
}

// textBar is a bar w cells wide, filled to f from one end (fromRight: anchored at its right end),
// with text written over it at the far end: dark on the filled part, light on the empty part, as
// scanline draws its bars.
func textBar(value string, f float64, w int, fill string, fromRight bool) string {
	if w < 2 {
		return ""
	}
	cells := []rune(strings.Repeat(" ", w))
	v := []rune(value)
	for i := range v { // the figure sits at the end away from the anchor
		p := i
		if !fromRight {
			p = w - len(v) + i
		}
		if p >= 0 && p < w {
			cells[p] = v[i]
		}
	}
	filled := max(0, min(w, int(f*float64(w)+0.5)))
	var b strings.Builder
	for i, c := range cells {
		on := i < filled
		if fromRight {
			on = i >= w-filled
		}
		st := lipgloss.NewStyle().Background(lipgloss.Color(BarEmpty)).Foreground(lipgloss.Color(Text))
		if on {
			st = lipgloss.NewStyle().Background(lipgloss.Color(fill)).Foreground(lipgloss.Color(Background)).Bold(true)
		}
		b.WriteString(st.Render(string(c)))
	}
	return b.String()
}

// ctxBar grows to the right as the context fills, its percentage at the far right.
func ctxBar(rec record.Record, w int) string {
	c := rec.Context
	if c == nil || c.Window == 0 || c.Tokens == 0 {
		return textBar("·", 0, w, Text, false)
	}
	f := float64(c.Tokens) / float64(c.Window)
	fill := Green
	switch {
	case f >= 0.9:
		fill = Red
	case f >= 0.7:
		fill = Amber
	}
	return textBar(fmt.Sprintf("%d%%", int(f*100)), f, w, fill, false)
}

// cacheBar drains toward the middle as the cache runs out, the time left at the far left.
func cacheBar(rec record.Record, st Status, now time.Time, w int) string {
	left, ok := cacheLeft(rec, now)
	switch {
	case !ok:
		return textBar("·", 0, w, Dim, true)
	case left <= 0:
		return textBar("cold", 0, w, Dim, true)
	}
	v := clock(left)
	if left >= 10*time.Minute {
		v = dur(left)
	}
	fill := Dim
	switch {
	case st.Needs && left < time.Minute:
		fill = Red
	case st.Needs:
		fill = Amber
	}
	return textBar(v, float64(left)/float64(time.Duration(rec.CacheTTL)*time.Millisecond), w, fill, true)
}

func plural(k int) string {
	if k == 1 {
		return ""
	}
	return "s"
}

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
	head := bar + " " + nameStyle.Render(label) + " "
	out := []Line{{Text: shade(head+faint.Render(strings.Repeat("─", max(0, w-ansi.StringWidth(head)))), here)}}
	for _, r := range rows {
		bg := here
		if r.Pane.Active && here != "" {
			bg = HerePane
		}
		for _, l := range agentLines(r, bar, nameColour, idle, seen, now, sel == r.Rec.Session, w) {
			l.Text = shade(l.Text, bg)
			out = append(out, l)
		}
	}
	return out
}

// agentLines draws one agent in three lines:
//
//	⠴ claude          >_1 🤖SSF  tools 54s
//	▃ Bash: go test ./...
//	  ctx        45%  cache       59m  ↑1
//
// Line 1 leads with the state (the one spinner, while any of its work runs, or a still glyph), then
// the name in its window's colour, what it has running, and the state's word and time. Line 2 says
// in words what it is doing or why it needs you, under a glyph for its burn rate. Line 3 holds the
// context and cache bars, their figures written over them, and how far its Claude Code is behind.
func agentLines(r Row, bar, nameColour string, idle bool, seen map[string]Seen, now time.Time, selected bool, w int) []Line {
	rec := r.Rec
	st := Classify(r, seen, now)
	ended := !r.Ended.IsZero()
	lead := bar
	if selected {
		lead = amber.Bold(true).Render("▌")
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
	tail := " " + st.Style.Render(st.Word) + " " + right(dim.Render(since), 4)
	work := ""
	if !ended {
		work = workMarks(rec)
	}
	head := lead + glyph + " "
	nw := w - ansi.StringWidth(head) - ansi.StringWidth(tail) - ansi.StringWidth(work)
	if nw < 6 { // too narrow for the marks: the name comes first
		work, nw = "", w-ansi.StringWidth(head)-ansi.StringWidth(tail)
	}
	first := head + fit(nameStyle.Render(Name(r)), nw) + work + tail

	second := lead + burnGlyph(rec.Session) + " " + message(r, st)

	third := lead + "  "
	if !ended {
		mark := ""
		if b := behind(rec.Version); b > 0 {
			mark = amber.Render(fmt.Sprintf(" ↑%d", b))
		}
		room := w - ansi.StringWidth(third) - ansi.StringWidth(mark) - 1
		half := room / 2
		third += ctxBar(rec, half) + " " + cacheBar(rec, st, now, room-half) + mark
	}
	return []Line{
		{Text: fit(first, w), Session: rec.Session},
		{Text: fit(second, w), Session: rec.Session},
		{Text: fit(third, w), Session: rec.Session},
	}
}

// Models by letter and colour (7:1 on Background).
var modelColour = map[string]string{"fable": "#ff87d7", "opus": "#d787ff", "sonnet": "#5fafff", "haiku": "#5fffaf", "default": Dim}

var modelLetter = map[string]string{"fable": "F", "opus": "O", "sonnet": "S", "haiku": "H", "default": "·"}

// workMarks is what an agent has running: a terminal glyph and count for shells, and a robot glyph with one letter per
// subagent by model (H S F O), or counts by model once there are more than five.
func workMarks(rec record.Record) string {
	var parts []string
	if n := shells(rec); n > 0 {
		parts = append(parts, dim.Render("\uf489 ")+text.Render(strconv.Itoa(n)))
	}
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
			models = append(models, "default")
		}
	}
	if len(models) > 0 {
		var b strings.Builder
		if len(models) <= 5 {
			for _, m := range models {
				b.WriteString(fg(modelColour[m]).Render(modelLetter[m]))
			}
		} else {
			n := map[string]int{}
			for _, m := range models {
				n[m]++
			}
			for _, k := range sortedKeys(n) {
				b.WriteString(fg(modelColour[k]).Render(modelLetter[k] + strconv.Itoa(n[k])))
			}
		}
		parts = append(parts, dim.Render("\U000f06a9 ")+b.String())
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

// message is line 2: what the agent is doing, or why it needs the person, in words.
func message(r Row, st Status) string {
	rec := r.Rec
	say := func(s string) string { return st.Style.Render(s) }
	switch st.Word {
	case "asks":
		reason := strings.TrimPrefix(strings.TrimPrefix(st.Detail, "asks: "), "permission: ")
		return say("wants to run " + reason)
	case "tools", "stuck":
		if len(rec.Fg) > 0 {
			f := rec.Fg[byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt })[0]]
			s := f.Tool
			if f.Command != "" {
				s += ": " + f.Command
			}
			return say(s)
		}
	case "think":
		return dim.Render("thinking")
	case "subs":
		n, _ := subagentCounts(rec)
		return dim.Render(fmt.Sprintf("its %d subagent%s at work", n, plural(n)))
	case "waits", "miss":
		return say(strings.Replace(st.Detail, "; the cache", " · cache", 1))
	case "done":
		return say("finished · your turn")
	}
	return st.Style.Render(st.Detail)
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

// textBar is a bar w cells wide filled to f, with label on the left and value on the right written
// over it: dark text on the filled part, light on the empty part, as scanline draws its bars.
func textBar(label, value string, f float64, w int, fill string) string {
	if w < 4 {
		return ""
	}
	cells := []rune(fit(label, w))
	v := []rune(value)
	for i := range v {
		if p := len(cells) - len(v) + i; p >= 0 {
			cells[p] = v[i]
		}
	}
	filled := max(0, min(w, int(f*float64(w)+0.5)))
	var b strings.Builder
	for i, c := range cells {
		st := lipgloss.NewStyle().Background(lipgloss.Color(BarEmpty)).Foreground(lipgloss.Color(Text))
		if i < filled {
			st = lipgloss.NewStyle().Background(lipgloss.Color(fill)).Foreground(lipgloss.Color(Background)).Bold(true)
		}
		b.WriteString(st.Render(string(c)))
	}
	return b.String()
}

func ctxBar(rec record.Record, w int) string {
	c := rec.Context
	if c == nil || c.Window == 0 || c.Tokens == 0 {
		return textBar("ctx", "·", 0, w, Text)
	}
	f := float64(c.Tokens) / float64(c.Window)
	fill := Green
	switch {
	case f >= 0.9:
		fill = Red
	case f >= 0.7:
		fill = Amber
	}
	return textBar("ctx", fmt.Sprintf("%d%%", int(f*100)), f, w, fill)
}

func cacheBar(rec record.Record, st Status, now time.Time, w int) string {
	left, ok := cacheLeft(rec, now)
	switch {
	case !ok:
		return textBar("cache", "·", 0, w, Dim)
	case left <= 0:
		return textBar("cache", "cold", 0, w, Dim)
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
	return textBar("cache", v, float64(left)/float64(time.Duration(rec.CacheTTL)*time.Millisecond), w, fill)
}

func plural(k int) string {
	if k == 1 {
		return ""
	}
	return "s"
}

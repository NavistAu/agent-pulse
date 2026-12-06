package tui

import (
	"fmt"
	"path/filepath"
	"sort"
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
	HereWindow = "#0d1f30" // navy: the window you are in
	HerePane   = "#1b3a57" // the selected agent, which follows the pane you are in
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
	idx, label := strconv.Itoa(p.Window), p.WindowName
	if multi {
		label = p.Session + ":" + label
	}
	if p.ID == "" {
		idx, label = "?", "elsewhere"
	}
	idxStyle := barStyle.Bold(true)
	if here != "" { // the window you are in: its number reversed in the corner
		idxStyle = lipgloss.NewStyle().Background(lipgloss.Color(barColour)).Foreground(lipgloss.Color(Background)).Bold(true)
	}
	// The window is a box drawn in its colour with no rows or columns of its own: its number sits in
	// the top-left corner, its name on the top edge, its left edge runs down the first column, and the
	// last line closes it.
	head := idxStyle.Render(idx) + " " + nameStyle.Render(label) + " "
	rule := max(0, w-ansi.StringWidth(head))
	tail := ""
	if dir := project(rows[0].Rec.Cwd); dir != "" && rule >= len([]rune(dir))+6 { // right-aligned, with a rule each side
		tail = " " + dim.Render(dir) + " " + barStyle.Render("─")
		rule -= ansi.StringWidth(tail)
	}
	out := []Line{{Text: shade(head+barStyle.Render(strings.Repeat("─", rule))+tail, here)}}
	for k, r := range rows {
		bg := here
		if sel == r.Rec.Session {
			bg = HerePane
		}
		ls := agentLines(r, k == len(rows)-1, barStyle.Render("│"), nameColour, idle, seen, now, w)
		if k == len(rows)-1 {
			last := ls[len(ls)-1].Text
			ls[len(ls)-1].Text = barStyle.Render("╰") + ansi.Cut(last, 1, ansi.StringWidth(last))
		}
		for _, l := range ls {
			l.Text = shade(l.Text, bg)
			out = append(out, l)
		}
	}
	return out
}

// project is where a window's work lives, as its parent and own folder ("personal/pulse"); a worktree
// under <repo>/.worktrees/ counts as its repo.
func project(cwd string) string {
	if i := strings.Index(cwd, "/.worktrees/"); i >= 0 {
		cwd = cwd[:i]
	}
	cwd = strings.TrimSuffix(cwd, "/")
	if cwd == "" {
		return ""
	}
	if cwd == homeDir {
		return "~"
	}
	base, parent := filepath.Base(cwd), filepath.Dir(cwd)
	if parent == homeDir {
		return "~/" + base
	}
	return filepath.Base(parent) + "/" + base
}

// Segment widths on an agent's first line. Like a meter's segment display, each piece of
// information always sits in its own place, shown dim at zero rather than left out.
const (
	segShells = 4  // terminal glyph, space, count
	segSubs   = 10 // a robot, then a model letter per subagent (or counts per model past four)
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
func agentLines(r Row, last bool, bar, nameColour string, idle bool, seen map[string]Seen, now time.Time, w int) []Line {
	rec := r.Rec
	st := Classify(r, seen, now)
	ended := !r.Ended.IsZero()
	branch, stem := "├", "│"
	if last {
		branch, stem = "└", " "
	}
	treeStyle := faint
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
	segs := " " + shellSeg(rec, ended) + " " + subSeg(rec, ended) + " " + fit(st.Style.Render(st.Word), segState)
	nw := w - ansi.StringWidth(head) - ansi.StringWidth(segs)
	shown := nameStyle.Render(Name(r))
	if r.Rang { // it rang and the person has not been to it since
		bs := green.Bold(true)
		if rec.Rang.Critical {
			bs = red.Bold(true)
		}
		shown = bs.Render(bellGlyph) + " " + shown
	}
	if a := rec.Address; a != "" && a != Name(r) { // named by its tag or bridge name: the address others message it by follows
		shown += " " + dim.Render(a)
	}
	first := head + fit(shown, nw) + segs

	in := bar + treeStyle.Render(stem)
	second := in + "  "
	if !ended {
		mark := ""
		if rec.Host != "agy" {
			if b := behind(rec.Version); b > 0 {
				mark = amber.Render(fmt.Sprintf(" ↑%d", b))
			}
		}
		room := w - ansi.StringWidth(second) - ansi.StringWidth(mark)
		if rec.Host == "agy" {
			if rec.CacheAlert != nil {
				alert := amber.Render("⚠ "+rec.CacheAlert.Kind) + " "
				second += alert + ctxBar(rec, max(0, room-ansi.StringWidth(alert)))
			} else {
				second += ctxBar(rec, room)
			}
		} else {
			half := room / 2
			second += cacheBar(rec, st, now, half) + faint.Render("│") + ctxBar(rec, room-half-1) + mark
		}
	}
	room := w - ansi.StringWidth(in) - 2
	msg, quiet := message(r, st, now, room)
	clock := ""
	switch {
	case ended:
	case st.Word == "waits" || st.Word == "miss" || st.Word == "subs" || st.Word == "quiet" || st.Word == "hung?":
		// waiting on its own work: how long since it last set any going, to spot a stall
		if at := lastStarted(rec); at > 0 {
			clock = dur(age(at, now))
		}
	case quiet && st.Spin == nil: // nothing to say and nothing running: how long it has sat
		clock = since
	}
	if clock != "" {
		msg = fit(msg, room-ansi.StringWidth(clock)-1) + " " + dim.Render(clock)
	}
	third := in + "  " + msg
	return []Line{
		{Text: fit(first, w), Session: rec.Session},
		{Text: fit(second, w), Session: rec.Session},
		{Text: fit(third, w), Session: rec.Session},
	}
}

// Model colours (7:1 on Background).
var (
	modelColour = map[string]string{"fable": "#ff87d7", "opus": "#d787ff", "sonnet": "#5fafff", "haiku": "#5fffaf", "default": Dim}
	modelLetter = map[string]string{"fable": "Ⓕ", "opus": "Ⓞ", "sonnet": "Ⓢ", "haiku": "Ⓗ", "default": "○"}
)

const (
	shellGlyph = ""          // nf-oct-terminal
	agentGlyph = "\U000f06a9" // nf-md-robot
	bellGlyph  = "\uf0f3"     // nf-fa-bell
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

// subSeg is a robot and one letter per running subagent, by model (H S F O); past four, a count per
// model, most first. Every circled letter keeps a blank cell after it: the terminal draws it into that
// cell, and squeezes it to half size when the next cell holds a character.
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
	if len(models) <= (segSubs-2)/2 { // a letter per subagent: Ⓗ Ⓢ Ⓞ Ⓕ, in its model's colour
		for _, m := range models {
			b.WriteString(fg(modelColour[m]).Render(modelLetter[m]) + " ")
		}
	} else { // a workflow's worth: a count per model, most first ("Ⓕ 20 Ⓢ 3")
		n := map[string]int{}
		for _, m := range models {
			n[m]++
		}
		keys := sortedKeys(n)
		sort.SliceStable(keys, func(i, j int) bool { return n[keys[i]] > n[keys[j]] })
		for _, k := range keys {
			b.WriteString(fg(modelColour[k]).Render(modelLetter[k]+" "+strconv.Itoa(n[k])) + " ")
		}
	}
	return fit(dim.Render(agentGlyph+" ")+b.String(), segSubs)
}

// message is line 3: what lines 1 and 2 cannot say, else the session's title.
// quiet is true when it has nothing of its own to say and shows the session's title instead.
func message(r Row, st Status, now time.Time, w int) (string, bool) {
	rec := r.Rec
	say := func(s string) string { return st.Style.Render(s) }
	switch st.Word {
	case "asks":
		return say("wants " + strings.TrimPrefix(strings.TrimPrefix(st.Detail, "asks: "), "permission: ")), false
	case "tools", "stuck":
		if len(rec.Fg) > 0 {
			f := rec.Fg[byStart(rec.Fg, func(f record.Fg) int64 { return f.StartedAt })[0]]
			what := f.Description // what the call says it does; a command's head says little
			if what == "" {
				what = f.Command
			}
			// The time it has left of its timeout underlines the words, shrinking to the middle.
			left := 1 - float64(now.Sub(time.UnixMilli(f.StartedAt)))/float64(callLimit(f, rec))
			colour := Dim
			if st.Word == "stuck" {
				colour = Amber
			}
			return underline(fit(st.Style.Render(toolGlyph(f.Tool)+" ")+text.Render(what), w), left, colour), false
		}
	case "waits", "miss":
		return say(strings.Replace(st.Detail, "; the cache", " · cache", 1)), false
	case "you":
		return say("needs you: " + rec.Waits), false
	case "fail", "lost", "peer", "loop", "check", "hung?", "quiet":
		return say(st.Detail), false
	}
	return faint.Render(rec.Title), true
}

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

// thinBar is a thin bar w cells wide filled to f, its label and figure outside it at the far end:
// "cache 58m ━━━━━━─────" anchored at the right (fromRight), "─────━━━━━━ 23% ctx" at the left.
func thinBar(label, value string, f float64, w int, s lipgloss.Style, fromRight bool) string {
	words := label + " " + value
	if fromRight {
		words = value + " " + label
	}
	bw := w - len([]rune(words)) - 1
	if bw < 3 {
		return fit("", w)
	}
	filled := max(0, min(bw, int(f*float64(bw)+0.5)))
	if fromRight {
		return dim.Render(label+" ") + s.Render(value) + " " + faint.Render(strings.Repeat("─", bw-filled)) + s.Render(strings.Repeat("━", filled))
	}
	return s.Render(strings.Repeat("━", filled)) + faint.Render(strings.Repeat("─", bw-filled)) + " " + s.Render(value) + dim.Render(" "+label)
}

// ctxBar grows from the middle to the right as the context fills.
func ctxBar(rec record.Record, w int) string {
	c := rec.Context
	if c == nil || c.Window == 0 || c.Tokens == 0 {
		return thinBar("ctx", "·", 0, w, dim, false)
	}
	f := float64(c.Tokens) / float64(c.Window)
	s := green
	switch {
	case f >= 0.9:
		s = red
	case f >= 0.7:
		s = amber
	}
	return thinBar("ctx", fmt.Sprintf("%d%%", int(f*100)), f, w, s, false)
}

// cacheBar drains toward the middle from the left as the cache runs out.
func cacheBar(rec record.Record, st Status, now time.Time, w int) string {
	left, ok := cacheLeft(rec, now)
	switch {
	case !ok:
		return thinBar("cache", "·", 0, w, dim, true)
	case left <= 0:
		return thinBar("cache", "cold", 0, w, dim, true)
	}
	v := clock(left)
	if left >= 10*time.Minute {
		v = dur(left)
	}
	s := dim
	switch {
	case st.Needs && left < time.Minute:
		s = red.Bold(true)
	case st.Needs:
		s = amber
	}
	return thinBar("cache", v, cacheFrac(rec, left), w, s, true)
}

// WindowColour is the colours of the window with tmux index w: full strength and the readable shade.
func WindowColour(w int) (bar, text string) { return windowColour(w) }

func plural(k int) string {
	if k == 1 {
		return ""
	}
	return "s"
}

// toolGlyph stands for a tool on the message line, where its name would cost a word.
func toolGlyph(tool string) string {
	switch tool {
	case "Bash", "run_command":
		return shellGlyph
	case "Read", "Grep", "Glob", "read_file", "grep_search", "find_by_name", "list_dir":
		return "\uf002" // nf-fa-search
	case "Edit", "Write", "NotebookEdit", "edit_file", "write_file", "replace_file_content", "multi_replace_file_content", "write_to_file":
		return "\uf040" // nf-fa-pencil
	case "WebFetch", "WebSearch", "search_web", "read_url_content":
		return "\uf0ac" // nf-fa-globe
	}
	return "\uf013" // nf-fa-cog
}

// underline marks the middle f (0–1) of a line with an underline in colour, shrinking toward the
// middle as f falls.
func underline(line string, f float64, colour string) string {
	w := ansi.StringWidth(line)
	n := max(0, min(w, int(f*float64(w)+0.5)))
	from := (w - n) / 2
	buf := uv.NewScreenBuffer(w, 1)
	uv.NewStyledString(line).Draw(buf, buf.Bounds())
	for x := from; x < from+n; x++ {
		if c := buf.CellAt(x, 0); c != nil {
			c.Style.Underline = uv.UnderlineStyleSingle
			c.Style.UnderlineColor = lipgloss.Color(colour)
		}
	}
	return buf.Render()
}

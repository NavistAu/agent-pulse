package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// Options draws a catalogue of ways to show each piece of information, each drawn on the same four
// agents in real colours, so the person can pick by eye. pulse options | less -R.

type agentSample struct {
	name, word, glyph, why string
	style                  lipgloss.Style
	needs, quiet           bool
	since, age             time.Duration
	shells                 int
	shellCmd               string
	subs                   [][2]string // type, model
	ctx                    float64
	ctxTok                 int
	cache                  time.Duration // left; negative once cold
	cost, burn             float64
	spark                  []float64
	model, version, branch string
	tree                   string // worktree, "" for none
	behind                 bool
	tasks                  [2]int // done, all
	keep, window, pane     int
	spin                   bool
}

var samples = []agentSample{
	{name: "claude", word: "tools", glyph: "⠴", style: text, spin: true, since: 54 * time.Second, age: 41 * time.Hour,
		shells: 1, shellCmd: "go test ./...", subs: [][2]string{{"Explore", "sonnet"}, {"Explore", "sonnet"}, {"Plan", "fable"}},
		ctx: 0.45, ctxTok: 450_000, cache: 59 * time.Minute, cost: 28.3, burn: 0.42, spark: []float64{0.1, 0.3, 0.2, 0.6, 0.9, 0.4},
		model: "opus", version: "2.1.322", behind: true, branch: "main", tasks: [2]int{4, 6}, window: 5, pane: 1},
	{name: "kobakuraku", word: "miss", glyph: "❄", style: red.Bold(true), needs: true, why: "shell + subagent 1h22, cache cold 1h17",
		since: 82 * time.Minute, age: 9 * time.Hour, shells: 1, shellCmd: "until ssh 10.0.0.55 grep -q …",
		subs: [][2]string{{"general-purpose", "default"}}, ctx: 0.58, ctxTok: 581_000, cache: -77 * time.Minute, cost: 221.2,
		spark: []float64{0, 0, 0, 0, 0, 0}, model: "opus", version: "2.1.322", behind: true, branch: "main", tree: "plan-12c",
		keep: 0, window: 3, pane: 1, spin: true},
	{name: "deploy", word: "asks", glyph: "!", style: red.Bold(true), needs: true, why: "asks: Bash rm -rf build/",
		since: 41 * time.Second, age: 2 * time.Hour, ctx: 0.92, ctxTok: 920_000, cache: 3*time.Minute + 10*time.Second,
		cost: 12.9, burn: 0.1, spark: []float64{0.2, 0.2, 0.1, 0.1, 0, 0}, model: "sonnet", version: "2.1.323", branch: "fix-auth",
		window: 2, pane: 2},
	{name: "pulse-cc1", word: "done", glyph: "◆", style: green.Bold(true), needs: true, why: "done · your turn",
		since: 43 * time.Minute, age: 5 * time.Hour, ctx: 0.05, ctxTok: 50_000, cache: 17 * time.Minute, cost: 0.4,
		spark: []float64{0, 0, 0, 0, 0, 0}, model: "haiku", version: "2.1.323", branch: "main", window: 5, pane: 3},
}

type option struct {
	label string
	pick  bool
	draw  func(s agentSample) string // one agent's line(s) in this representation
}

type topic struct {
	title, note string
	opts        []option
}

func (s agentSample) cacheText() string {
	if s.cache < 0 {
		return "cold"
	}
	if s.cache < 10*time.Minute {
		return clock(s.cache)
	}
	return dur(s.cache)
}

func (s agentSample) cacheStyle() lipgloss.Style {
	switch {
	case s.cache < 0:
		return red
	case s.needs && s.cache < 5*time.Minute:
		return red.Bold(true)
	case s.needs:
		return amber
	}
	return dim
}

func (s agentSample) cacheFrac() float64 { return max(0, float64(s.cache)/float64(time.Hour)) }

func modelsOf(s agentSample) map[string]int {
	n := map[string]int{}
	for _, x := range s.subs {
		n[x[1]]++
	}
	return n
}

func typesOf(s agentSample) map[string]int {
	n := map[string]int{}
	for _, x := range s.subs {
		n[x[0]]++
	}
	return n
}

var modelColour = map[string]string{"fable": "#ff87d7", "opus": "#d787ff", "sonnet": "#5fafff", "haiku": "#5fffaf", "default": Dim}

func name(s agentSample) string { return text.Bold(s.needs).Render(fit(s.name, 11)) }

func topics() []topic {
	n := func(s agentSample) string { return name(s) + " " }
	return []topic{
		{"Agent name", "", []option{
			{"tmux-bridge name, else folder", false, func(s agentSample) string { return text.Render(s.name) }},
			{"folder:branch", false, func(s agentSample) string { return text.Render(s.name) + dim.Render(":"+s.branch) }},
			{"pane number only", false, func(s agentSample) string { return dim.Render(fmt.Sprintf("%d.%d", s.window, s.pane)) }},
			{"name in its window's colour", true, func(s agentSample) string {
				_, c := windowColour(s.window)
				return fg(c).Bold(true).Render(s.name)
			}},
		}},
		{"Where it is, and where you are", "", []option{
			{"window heading + coloured bar", true, func(s agentSample) string {
				b, c := windowColour(s.window)
				return fg(b).Render("▎") + fg(c).Bold(true).Render(fmt.Sprintf("%d ", s.window)) + faint.Render("── ") + text.Render(s.name)
			}},
			{"window.pane prefix", false, func(s agentSample) string {
				return dim.Render(fmt.Sprintf("%d.%d ", s.window, s.pane)) + text.Render(s.name)
			}},
			{"current pane number in tab blue", false, func(s agentSample) string {
				st := dim
				if s.name == "claude" {
					st = current.Bold(true)
				}
				return st.Render(fmt.Sprint(s.pane)) + " " + text.Render(s.name)
			}},
			{"selection bracket", false, func(s agentSample) string {
				m := " "
				if s.name == "claude" {
					m = amber.Bold(true).Render("▌")
				}
				return m + text.Render(s.name)
			}},
		}},
		{"State", "", []option{
			{"word", false, func(s agentSample) string { return n(s) + s.style.Render(s.word) }},
			{"glyph", false, func(s agentSample) string { return n(s) + s.style.Render(s.glyph) }},
			{"glyph + word", true, func(s agentSample) string { return n(s) + s.style.Render(s.glyph+" "+s.word) }},
			{"coloured block at the left", false, func(s agentSample) string {
				c := Dim
				switch {
				case s.word == "done":
					c = Green
				case s.needs:
					c = Red
				case s.spin:
					c = Text
				}
				return fg(c).Render("█") + " " + name(s)
			}},
			{"row tinted by state", false, func(s agentSample) string {
				bg := "#121212"
				switch {
				case s.word == "done":
					bg = "#0f2410"
				case s.needs:
					bg = "#2a0f0f"
				}
				return lipgloss.NewStyle().Background(lipgloss.Color(bg)).Render(fit(text.Render(s.name)+" "+s.style.Render(s.word), 24))
			}},
		}},
		{"Work running (motion)", "drawn as one frame here; these move", []option{
			{"one spinner", true, func(s agentSample) string {
				g := " "
				if s.spin {
					g = "⠴"
				}
				return n(s) + text.Render(g)
			}},
			{"a spinner per kind of work", false, func(s agentSample) string {
				var g []string
				if s.word == "tools" {
					g = append(g, "⠴")
				}
				if s.shells > 0 {
					g = append(g, "◑")
				}
				if len(s.subs) > 0 {
					g = append(g, "⣻")
				}
				return n(s) + text.Render(strings.Join(g, " "))
			}},
			{"pulsing dot", false, func(s agentSample) string {
				g := faint.Render("●")
				if s.spin {
					g = text.Render("●")
				}
				return n(s) + g
			}},
			{"no motion, ticking timer", false, func(s agentSample) string { return n(s) + dim.Render(dur(s.since)) }},
		}},
		{"Time in state", "", []option{
			{"elapsed, right-aligned", false, func(s agentSample) string { return n(s) + right(dim.Render(dur(s.since)), 6) }},
			{"clock time it began", false, func(s agentSample) string {
				return n(s) + dim.Render("since "+time.Date(2026, 11, 13, 9, 40, 0, 0, time.Local).Add(-s.since).Format("15:04"))
			}},
			{"elapsed, amber past a threshold", true, func(s agentSample) string {
				st := dim
				if s.since > 10*time.Minute && s.needs {
					st = amber
				}
				return n(s) + right(st.Render(dur(s.since)), 6)
			}},
		}},
		{"Why it needs you", "", []option{
			{"second line, only while it needs you", true, func(s agentSample) string {
				out := n(s) + s.style.Render(s.glyph+" "+s.word)
				if s.needs {
					out += "\n" + strings.Repeat(" ", 4) + s.style.Render(s.why)
				}
				return out
			}},
			{"in place of the name", false, func(s agentSample) string {
				if s.needs {
					return s.style.Render(s.why)
				}
				return text.Render(s.name)
			}},
			{"inspector only", false, func(s agentSample) string { return n(s) + s.style.Render(s.word) }},
		}},
		{"Shells", "", []option{
			{"shells 2", false, func(s agentSample) string { return n(s) + countWord("shells", s.shells) }},
			{"2 sh", false, func(s agentSample) string { return n(s) + countWord("sh", s.shells) }},
			{"one dot per shell", false, func(s agentSample) string { return n(s) + text.Render(strings.Repeat("●", s.shells)) }},
			{"longest command", false, func(s agentSample) string {
				if s.shells == 0 {
					return n(s)
				}
				return n(s) + dim.Render(fit(s.shellCmd, 22))
			}},
			{"in words, hidden at zero", true, func(s agentSample) string {
				if s.shells == 0 {
					return n(s)
				}
				return n(s) + text.Render(fmt.Sprintf("%d shell%s", s.shells, plural(s.shells)))
			}},
		}},
		{"Subagents", "", []option{
			{"count", false, func(s agentSample) string { return n(s) + countWord("subagents", len(s.subs)) }},
			{"by model", false, func(s agentSample) string { return n(s) + text.Render(counted(modelsOf(s))) }},
			{"by type", false, func(s agentSample) string { return n(s) + text.Render(counted(typesOf(s))) }},
			{"type·model pairs", false, func(s agentSample) string {
				var p []string
				for _, x := range s.subs {
					p = append(p, x[0]+"·"+x[1])
				}
				return n(s) + dim.Render(strings.Join(p, " "))
			}},
			{"one dot per subagent, coloured by model", true, func(s agentSample) string {
				var b strings.Builder
				for _, x := range s.subs {
					b.WriteString(fg(modelColour[x[1]]).Render("●"))
				}
				return n(s) + b.String()
			}},
		}},
		{"Task progress", "", []option{
			{"4/6", false, func(s agentSample) string { return n(s) + tasksText(s) }},
			{"bar", false, func(s agentSample) string {
				if s.tasks[1] == 0 {
					return n(s)
				}
				return n(s) + meter(float64(s.tasks[0])/float64(s.tasks[1]), 10, green)
			}},
			{"bar + 4/6", true, func(s agentSample) string {
				if s.tasks[1] == 0 {
					return n(s)
				}
				return n(s) + meter(float64(s.tasks[0])/float64(s.tasks[1]), 8, green) + " " + tasksText(s)
			}},
		}},
		{"Context used", "", []option{
			{"45%", false, func(s agentSample) string { return n(s) + ctxStyle(s.ctx).Render(fmt.Sprintf("%d%%", int(s.ctx*100))) }},
			{"bar", false, func(s agentSample) string { return n(s) + meter(s.ctx, 12, ctxStyle(s.ctx)) }},
			{"bar + %", true, func(s agentSample) string {
				return n(s) + meter(s.ctx, 10, ctxStyle(s.ctx)) + " " + ctxStyle(s.ctx).Render(fmt.Sprintf("%d%%", int(s.ctx*100)))
			}},
			{"tokens", false, func(s agentSample) string { return n(s) + dim.Render(kTokens(s.ctxTok)+"/1M") }},
			{"tint behind the row", false, func(s agentSample) string {
				w := 24
				k := int(s.ctx*float64(w) + 0.5)
				line := fit(text.Render(s.name), w)
				return lipgloss.NewStyle().Background(lipgloss.Color(CtxTint)).Render(line[:min(len(line), k)]) + line[min(len(line), k):]
			}},
		}},
		{"Cache left", "", []option{
			{"countdown", false, func(s agentSample) string { return n(s) + s.cacheStyle().Render(s.cacheText()) }},
			{"draining bar", false, func(s agentSample) string { return n(s) + meter(s.cacheFrac(), 12, s.cacheStyle()) }},
			{"countdown + draining bar", true, func(s agentSample) string {
				return n(s) + meter(s.cacheFrac(), 10, s.cacheStyle()) + " " + s.cacheStyle().Render(s.cacheText())
			}},
			{"warm / cold", false, func(s agentSample) string {
				if s.cache < 0 {
					return n(s) + red.Render("cold")
				}
				return n(s) + dim.Render("warm")
			}},
		}},
		{"Context and cache together", "the two resources side by side", []option{
			{"two bars, units label them", false, func(s agentSample) string {
				return n(s) + meter(s.ctx, 6, ctxStyle(s.ctx)) + ctxStyle(s.ctx).Render(fmt.Sprintf("%3d%%", int(s.ctx*100))) + " " +
					meter(s.cacheFrac(), 6, s.cacheStyle()) + " " + s.cacheStyle().Render(s.cacheText())
			}},
			{"stacked half-block (ctx above, cache below)", false, func(s agentSample) string {
				w := 14
				top, bottom := int(s.ctx*float64(w)+0.5), int(s.cacheFrac()*float64(w)+0.5)
				var b strings.Builder
				for x := range w {
					c := lipgloss.NewStyle().Foreground(lipgloss.Color(Faint)).Background(lipgloss.Color("#1c1c1c"))
					if x < top {
						c = c.Foreground(lipgloss.Color(Text))
					}
					if x < bottom {
						c = c.Background(lipgloss.Color(Amber))
					}
					b.WriteString(c.Render("▀"))
				}
				return n(s) + b.String()
			}},
			{"numbers only", true, func(s agentSample) string {
				return n(s) + ctxStyle(s.ctx).Render(fmt.Sprintf("%d%%", int(s.ctx*100))) + dim.Render(" · ") + s.cacheStyle().Render(s.cacheText())
			}},
		}},
		{"Cost and burn", "", []option{
			{"$ so far", false, func(s agentSample) string { return n(s) + dim.Render(fmt.Sprintf("$%.0f", s.cost)) }},
			{"$/min now", false, func(s agentSample) string { return n(s) + dim.Render(fmt.Sprintf("$%.2f/m", s.burn)) }},
			{"sparkline", true, func(s agentSample) string { return n(s) + amber.Render(sparkline(s.spark)) }},
			{"$ coloured by size", false, func(s agentSample) string {
				st := dim
				switch {
				case s.cost > 100:
					st = red
				case s.cost > 20:
					st = amber
				}
				return n(s) + st.Render(fmt.Sprintf("$%.0f", s.cost))
			}},
		}},
		{"Model", "", []option{
			{"name", false, func(s agentSample) string { return n(s) + dim.Render(s.model) }},
			{"one-letter badge", false, func(s agentSample) string {
				return n(s) + lipgloss.NewStyle().Foreground(lipgloss.Color(Background)).Background(lipgloss.Color(modelColour[s.model])).Render(" "+strings.ToUpper(s.model[:1])+" ")
			}},
			{"name in the model's colour", true, func(s agentSample) string { return n(s) + fg(modelColour[s.model]).Render(s.model) }},
		}},
		{"Claude Code version", "", []option{
			{"number", false, func(s agentSample) string { return n(s) + dim.Render(s.version) }},
			{"↑ when behind", true, func(s agentSample) string {
				if s.behind {
					return n(s) + amber.Render("↑")
				}
				return n(s)
			}},
		}},
		{"Branch or worktree", "", []option{
			{"branch", false, func(s agentSample) string { return n(s) + dim.Render(s.branch) }},
			{"worktree only", true, func(s agentSample) string {
				if s.tree == "" {
					return n(s)
				}
				return n(s) + fg(PaneTag).Render("⎇ "+s.tree)
			}},
			{"branch, coloured off main", false, func(s agentSample) string {
				st := dim
				if s.branch != "main" {
					st = amber
				}
				return n(s) + st.Render(s.branch)
			}},
		}},
		{"Session age", "", []option{
			{"41h", true, func(s agentSample) string { return n(s) + dim.Render(dur(s.age)) }},
			{"inspector only", false, func(s agentSample) string { return n(s) }},
		}},
	}
}

func countWord(label string, k int) string {
	if k == 0 {
		return faint.Render(label + " ·")
	}
	return text.Render(fmt.Sprintf("%s %d", label, k))
}

func plural(k int) string {
	if k == 1 {
		return ""
	}
	return "s"
}

func tasksText(s agentSample) string {
	if s.tasks[1] == 0 {
		return faint.Render("·")
	}
	return text.Render(fmt.Sprintf("%d/%d", s.tasks[0], s.tasks[1]))
}

// Options is the whole catalogue as text for a pager.
func Options() string {
	var b strings.Builder
	b.WriteString(fg(Current).Bold(true).Render("pulse: ways to show each piece") + "\n")
	b.WriteString(dim.Render("Each option is drawn on the same four agents. ★ is my pick. Note the letters you want.") + "\n")
	for i, t := range topics() {
		b.WriteString("\n" + bold(fmt.Sprintf("%d. %s", i+1, t.title)))
		if t.note != "" {
			b.WriteString(dim.Render("  (" + t.note + ")"))
		}
		b.WriteString("\n")
		for j, o := range t.opts {
			star := ""
			if o.pick {
				star = amber.Render(" ★")
			}
			b.WriteString(fmt.Sprintf("  %s %s%s\n", text.Bold(true).Render(fmt.Sprintf("%d%c", i+1, 'a'+j)), dim.Render(o.label), star))
			for _, s := range samples {
				for _, l := range strings.Split(o.draw(s), "\n") {
					b.WriteString("      " + l + "\n")
				}
			}
		}
	}
	return b.String()
}

func bold(s string) string {
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(Text)).Render(s)
}

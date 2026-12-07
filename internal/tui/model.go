package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"pulse/internal/awake"
	"pulse/internal/memory"
	"pulse/internal/record"
	"pulse/internal/source"
	"pulse/internal/tmux"
)

// snapMsg is every session on this server and its panes, from comb.
type snapMsg struct {
	recs  []record.Record
	panes map[string]tmux.Pane
	at    time.Time
}
type statusMsg string
type tickMsg time.Time

type sample struct {
	at   time.Time
	cost float64
}

type model struct {
	socket string
	status string
	recs    []record.Record
	panes   map[string]tmux.Pane
	dialogs map[string]string // pane id -> detected dialog reason (permission/question/auth prompt)
	seen    map[string]Seen
	ghosts map[string]Row       // sessions that disappeared, kept for ghostFor
	been   map[string]time.Time // when the person was last in each session's pane
	costs  map[string][]sample  // one cost reading per burnStep, for the burn sparkline
	sel    string               // the selected session's id: selection follows the session
	focus  string               // the session in the person's current pane, as last seen
	offset int                  // first list line shown
	lines  []Line               // the list as last drawn, for clicks
	listAt int                  // the screen row the list starts on
	w, h   int
	now    time.Time
	popup  bool   // enter jumps and quits; a sidebar stays
	width  int    // as a sidebar, the width to hold: the layout engine widens it as panes close; 0 for none
	pane   string // its own pane
	jump   string
	note   string
	noteAt time.Time

	memPath    string                  // where memory lives; "" keeps none (tests)
	mem        memory.Memory           // as last read and noted
	remembered []memory.Agent          // agents in memory with no live session
	about      map[string]memory.About // what each remembered agent was about, read once from its transcript
	restore    bool                    // pulse restore: open on the remembered section
}

const (
	burnStep  = 30 * time.Second
	burnKeep  = 20
	chromeTop = 1 // headline
)

func newModel(socket string) *model {
	return &model{socket: socket, status: "connecting", dialogs: map[string]string{}, seen: map[string]Seen{}, ghosts: map[string]Row{},
		costs: map[string][]sample{}, been: map[string]time.Time{}, about: map[string]memory.About{}, now: time.Now(), w: 40, h: 40}
}

func tick() tea.Cmd { return tea.Tick(refresh, func(t time.Time) tea.Msg { return tickMsg(t) }) }

func (m *model) Init() tea.Cmd { return tick() }

func (m *model) rows() []Row {
	rows := Rows(m.recs, m.panes)
	for _, g := range m.ghosts {
		rows = append(rows, g)
	}
	sortRows(rows)
	for i, r := range rows {
		rows[i].Been = m.been[r.Rec.Session]
		rows[i].Rang = r.Rec.Rang.At > 0 && time.UnixMilli(r.Rec.Rang.At).After(rows[i].Been)
		if r.Rec.Tmux != nil {
			rows[i].Dialog = m.dialogs[r.Rec.Tmux.Pane]
		}
	}
	return rows
}

// apply takes a new snapshot: sessions that vanished become ghosts, seq changes refresh liveness.
func (m *model) apply(s snapMsg) {
	m.now = s.at
	live := map[string]bool{}
	for _, r := range s.recs {
		live[r.Session] = true
		delete(m.ghosts, r.Session)
		if v, ok := m.seen[r.Session]; !ok || v.Seq != r.Seq {
			m.seen[r.Session] = Seen{Seq: r.Seq, At: m.now}
		}
		cs := m.costs[r.Session]
		if r.Cost > 0 && (len(cs) == 0 || m.now.Sub(cs[len(cs)-1].at) >= burnStep) {
			cs = append(cs, sample{m.now, r.Cost})
			m.costs[r.Session] = cs[max(0, len(cs)-burnKeep):]
		}
	}
	for _, r := range Rows(m.recs, m.panes) {
		if !live[r.Rec.Session] {
			r.Ended = m.now
			m.ghosts[r.Rec.Session] = r
		}
	}
	m.recs, m.panes = s.recs, s.panes
	m.follow()
	m.remember(true)
}

// remember reads memory again (another sidebar may have written it), notes the live sessions when
// note is set, saves, and works out what is remembered.
func (m *model) remember(note bool) {
	if m.memPath == "" {
		return
	}
	m.mem = memory.Load(m.memPath)
	if note {
		memory.Note(m.mem, m.recs, m.panes, memory.Exited(m.exitedDir(), m.now), m.now)
		_ = memory.Save(m.memPath, m.mem) // shortcut: a failed save waits for the next record
	}
	m.remembered = memory.Remembered(m.mem, m.recs)
	for _, a := range m.remembered {
		if _, ok := m.about[a.Session]; !ok {
			m.about[a.Session] = memory.Describe(a.Session)
		}
	}
	if m.restore && len(m.remembered) > 0 {
		m.sel, m.restore = memWin+winKey(m.remembered[0]), false
	}
}

// exitedDir is where the mod marks sessions ended on purpose: beside memory.
func (m *model) exitedDir() string { return filepath.Join(filepath.Dir(m.memPath), "exited") }

// selectedWin is the remembered window whose heading is selected.
func (m *model) selectedWin() ([]memory.Agent, bool) {
	for _, win := range byWindow(m.remembered) {
		if memWin+winKey(win[0]) == m.sel {
			return win, true
		}
	}
	return nil, false
}

// selectedMem is the selected remembered agent; on a window's heading, its first agent.
func (m *model) selectedMem() (memory.Agent, bool) {
	if win, ok := m.selectedWin(); ok {
		return win[0], true
	}
	for _, a := range m.remembered {
		if memSel+a.Session == m.sel {
			return a, true
		}
	}
	return memory.Agent{}, false
}

// order is every selectable id, live sessions then remembered windows and their agents, as drawn.
func (m *model) order() []string {
	var ids []string
	for _, r := range m.rows() {
		ids = append(ids, r.Rec.Session)
	}
	for _, win := range byWindow(m.remembered) {
		ids = append(ids, memWin+winKey(win[0]))
		for _, a := range win {
			ids = append(ids, memSel+a.Session)
		}
	}
	return ids
}

// act resumes or forgets the remembered agents at a level around the selection; on a window's
// heading, an agent's key acts on the window.
func (m *model) act(resume bool, level string) tea.Cmd {
	sel, ok := m.selectedMem()
	if !ok && level != "all" {
		m.say("select a remembered agent")
		return nil
	}
	if _, win := m.selectedWin(); win && level == "agent" {
		level = "window"
	}
	as := scope(m.remembered, sel, level)
	if len(as) == 0 {
		return nil
	}
	before, wasSel := m.order(), m.sel
	m.mem = memory.Load(m.memPath)
	ws := rebuilds(as, m.remembered, m.mem)
	for _, a := range as {
		delete(m.mem.Agents, a.Session) // resumed, each comes back live and is noted again
	}
	_ = memory.Save(m.memPath, m.mem)
	m.remembered = memory.Remembered(m.mem, m.recs)
	m.sel = m.nextMemSel(before, wasSel)
	if !resume {
		m.say(fmt.Sprintf("forgot %d", len(as)))
		return nil
	}
	m.say(fmt.Sprintf("resuming %d in %d window%s", len(as), len(ws), plural(len(ws))))
	socket := m.socket
	return func() tea.Msg {
		for _, w := range ws {
			if _, err := tmux.Resume(socket, w); err != nil {
				return noteMsg("resume failed: " + err.Error())
			}
		}
		return nil
	}
}

// nextMemSel picks where the caret lands after remembered items are removed: the next surviving
// remembered item of the same kind (agent or window heading) in before, else the previous one,
// else m.home(). Keeping agents on agents avoids landing on a window heading where a follow-up `x`
// would forget the whole window.
func (m *model) nextMemSel(before []string, wasSel string) string {
	if len(m.remembered) == 0 {
		return m.home()
	}
	prefix := memSel
	if strings.HasPrefix(wasSel, memWin) {
		prefix = memWin
	}
	after := map[string]bool{}
	for _, id := range m.order() {
		if strings.HasPrefix(id, prefix) {
			after[id] = true
		}
	}
	pos := -1
	for i, id := range before {
		if id == wasSel {
			pos = i
			break
		}
	}
	if pos >= 0 {
		for i := pos + 1; i < len(before); i++ {
			if after[before[i]] {
				return before[i]
			}
		}
		for i := pos - 1; i >= 0; i-- {
			if after[before[i]] {
				return before[i]
			}
		}
	}
	for _, id := range m.order() {
		if after[id] {
			return id
		}
	}
	return m.home()
}

type noteMsg string

// follow moves the selection to the person's current pane whenever their focus moves; between
// moves, the keys move it.
func (m *model) follow() {
	// shortcut: the active pane of every session's active window counts as visited, attached or not;
	// read session_attached if a detached session's bells go unmarked.
	for _, r := range Rows(m.recs, m.panes) {
		if r.Pane.Active && r.Pane.WindowActive {
			m.been[r.Rec.Session] = m.now
		}
	}
	// Only a move to a Claude pane moves the selection: focusing the sidebar itself (or a shell)
	// leaves it where it was.
	if cur := m.current(); cur != m.focus {
		m.focus = cur
		if cur != "" {
			m.sel = cur
		}
	}
	if m.sel == "" {
		m.sel = m.home()
	}
}

// current is the session in the person's current pane; "" when that pane runs none.
func (m *model) current() string {
	for _, r := range Rows(m.recs, m.panes) {
		if r.Pane.Active && r.Pane.WindowActive {
			return r.Rec.Session
		}
	}
	return ""
}

// home is the session the sidebar opens on: the one in the person's current pane, else the first
// in the sidebar's own window, else the first.
func (m *model) home() string {
	if cur := m.current(); cur != "" {
		return cur
	}
	rows := m.rows()
	if own, ok := m.panes[m.pane]; ok {
		for _, r := range rows {
			if r.Pane.Session == own.Session && r.Pane.Window == own.Window {
				return r.Rec.Session
			}
		}
	}
	if len(rows) > 0 {
		return rows[0].Rec.Session
	}
	return ""
}

func (m *model) expire() {
	for id, g := range m.ghosts {
		if m.now.Sub(g.Ended) > ghostFor {
			delete(m.ghosts, id)
			delete(m.seen, id)
			delete(m.costs, id)
		}
	}
}

// burn is dollars per minute between successive cost readings.
func (m *model) burn(id string) []float64 {
	cs := m.costs[id]
	var out []float64
	for i := 1; i < len(cs); i++ {
		if d := cs[i].at.Sub(cs[i-1].at).Minutes(); d > 0 {
			out = append(out, (cs[i].cost-cs[i-1].cost)/d)
		}
	}
	return out
}

// newest is the newest Claude Code version any session runs.
func (m *model) newest() string {
	best := ""
	for _, r := range m.recs {
		if r.Host != "agy" && newer(r.Version, best) {
			best = r.Version
		}
	}
	return best
}

// newer compares dotted versions numerically ("2.1.322" > "2.1.99").
func newer(a, b string) bool {
	pa, pb := strings.Split(strings.SplitN(a, "-", 2)[0], "."), strings.Split(strings.SplitN(b, "-", 2)[0], ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func (m *model) selected() (Row, bool) {
	for _, r := range m.rows() {
		if r.Rec.Session == m.sel {
			return r, true
		}
	}
	return Row{}, false
}

func (m *model) move(d int) {
	ids := m.order()
	for i, id := range ids {
		if id == m.sel && i+d >= 0 && i+d < len(ids) {
			m.sel = ids[i+d]
			return
		}
	}
	if len(ids) > 0 && m.sel == "" {
		m.sel = ids[0]
	}
}

// next selects the next session, in list order, that needs the person.
func (m *model) next() {
	rows := m.rows()
	start := 0
	for i, r := range rows {
		if r.Rec.Session == m.sel {
			start = i + 1
		}
	}
	for k := range rows {
		r := rows[(start+k)%len(rows)]
		if Classify(r, m.seen, m.now).Needs {
			m.sel = r.Rec.Session
			return
		}
	}
	m.say("nothing needs you")
}

// window selects the first session in the window with tmux index n.
func (m *model) window(n int) {
	for _, r := range m.rows() {
		if r.Pane.ID != "" && r.Pane.Window == n {
			m.sel = r.Rec.Session
			return
		}
	}
	m.say("no session in window " + strconv.Itoa(n))
}

func (m *model) say(s string) { m.note, m.noteAt = s, m.now }

// goTo jumps to the selected session's pane; a popup then quits.
func (m *model) goTo() tea.Cmd {
	r, ok := m.selected()
	switch {
	case !ok:
		return nil
	case !r.Ended.IsZero() || r.Pane.ID == "":
		m.say("that pane is gone")
		return nil
	case m.popup:
		m.jump = r.Rec.Tmux.Pane
		return tea.Quit
	}
	if err := tmux.Jump(m.socket, r.Rec.Tmux.Pane); err != nil {
		m.say("jump failed")
	}
	return nil
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		if m.width > 0 && m.pane != "" && msg.Width != m.width {
			socket, pane, width := m.socket, m.pane, m.width
			return m, func() tea.Msg { _ = tmux.Resize(socket, pane, width); return nil }
		}
	case tickMsg:
		m.now = time.Time(msg)
		m.expire()
		if m.note != "" && m.now.Sub(m.noteAt) > 3*time.Second {
			m.note = ""
		}
		return m, tick()
	case statusMsg:
		m.status = string(msg)
	case snapMsg:
		m.apply(msg)
	case panesMsg:
		m.panes = msg
		m.follow()
		m.remember(false)
	case dialogsMsg:
		m.dialogs = msg
	case noteMsg:
		m.say(string(msg))
	case tea.MouseClickMsg:
		y := msg.Mouse().Y - m.listAt + m.offset
		if y >= 0 && y < len(m.lines) && m.lines[y].Session != "" {
			m.sel = m.lines[y].Session // a click selects; enter or space goes there
		}
	case tea.KeyPressMsg:
		k := msg.String()
		switch k {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "n", "tab":
			m.next()
		case "enter", "space":
			if _, ok := m.selectedMem(); ok {
				return m, m.act(true, "agent")
			}
			return m, m.goTo()
		case "r", "R", "ctrl+r", "A":
			return m, m.act(true, map[string]string{"r": "agent", "R": "window", "ctrl+r": "session", "A": "all"}[k])
		case "x", "X", "ctrl+x":
			return m, m.act(false, map[string]string{"x": "agent", "X": "window", "ctrl+x": "session"}[k])
		case "f":
			if r, ok := m.selected(); ok && r.Rec.Handover && r.Ended.IsZero() && r.Pane.ID != "" {
				socket, pane, cwd, cmd := m.socket, r.Pane.ID, r.Rec.Cwd, freshCommand(r.Rec.Session)
				return m, func() tea.Msg {
					if err := tmux.Respawn(socket, pane, cwd, cmd); err != nil {
						return noteMsg("fresh session failed: " + err.Error())
					}
					return noteMsg("fresh session from the handover")
				}
			}
		case "i":
			if r, ok := m.selected(); ok && r.Ended.IsZero() && r.Pane.ID != "" {
				socket, pane := m.socket, r.Pane.ID
				return m, func() tea.Msg { _ = tmux.TogglePark(socket, pane); return nil }
			}
		default:
			if n, err := strconv.Atoi(k); err == nil && len(k) == 1 {
				m.window(n)
			}
		}
	}
	return m, nil
}

// inspectHeight is the inspection pane's share of the screen.
func inspectHeight(h int) int { return max(8, min(18, h*2/5)) }

func (m *model) View() tea.View {
	tv := tea.NewView(m.Render())
	tv.AltScreen = true
	tv.MouseMode = tea.MouseModeCellMotion
	return tv
}

// Render draws the whole screen at the model's size.
func (m *model) Render() string {
	w, h := max(m.w, 30), max(m.h, 16)
	rows := m.rows()
	clock := dim.Render(m.now.Format("15:04"))
	if awake.On() { // battery sleep is off: never let it be forgotten
		clock = amber.Bold(true).Render("awake") + " " + clock
	}
	if m.status != "comb live" {
		clock = amber.Render(m.status) + " " + clock
	}
	head := " " + fg(Current).Bold(true).Render("pulse") + "  " + Headline(rows, m.seen, m.now)
	out := []string{fit(head, w-ansi.StringWidth(clock)-1) + clock + " "}

	ih := inspectHeight(h)
	room := h - chromeTop - ih - 1
	BurnOf, Newest = m.burn, m.newest()
	m.lines = List(rows, m.seen, m.now, m.sel, w)
	if len(rows) == 0 {
		m.lines = []Line{{Text: dim.Render(" no Claude sessions on this tmux server")}}
	}
	m.lines = append(m.lines, rememberedLines(m.remembered, m.about, m.sel, m.now, w)...)
	first, last := -1, -1
	for i, l := range m.lines {
		if l.Session == m.sel {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first >= 0 {
		// Keep the selection in view, with its window heading when it fits.
		if first-1 < m.offset {
			m.offset = max(0, first-1)
		}
		if last >= m.offset+room {
			m.offset = last - room + 1
		}
	}
	m.offset = max(0, min(m.offset, len(m.lines)-room))
	m.listAt = len(out)
	for i := range room {
		s := ""
		if j := m.offset + i; j < len(m.lines) {
			s = m.lines[j].Text
		}
		out = append(out, fit(s, w))
	}

	var insp []string
	if r, ok := m.selected(); ok {
		insp = Inspect(r, m.seen, m.now, m.newest(), m.burn(r.Rec.Session), w-1)
	} else if win, ok := m.selectedWin(); ok {
		insp = inspectWindow(win, m.about, w-1)
	} else if a, ok := m.selectedMem(); ok {
		insp = inspectRemembered(a, m.about[a.Session], m.now, w-1)
	}
	for i := range ih {
		s := ""
		if i < len(insp) {
			s = " " + insp[i]
		}
		if i == ih-1 && len(insp) > ih {
			s = dim.Render(" …")
		}
		out = append(out, fit(s, w))
	}

	foot := dim.Render(" ↑↓ select  ⏎␣ go  n needs you  i park  q quit")
	if _, ok := m.selectedWin(); ok {
		foot = dim.Render(" ⏎/r resume window  ^R session  A all  x forget")
	} else if _, ok := m.selectedMem(); ok {
		foot = dim.Render(" ⏎/r resume  R window  ^R session  A all  x forget")
	}
	if m.note != "" {
		foot = " " + amber.Render(m.note)
	}
	out = append(out, fit(foot, w))
	return strings.Join(out, "\n")
}

// Run shows the sidebar until q. A click selects; enter or space moves this client to the session's pane; as a
// popup it then quits.
func Run(popup bool, width int, restore bool) error {
	m := newModel(record.Socket(os.Getenv("TMUX")))
	m.popup, m.width, m.pane = popup, width, os.Getenv("TMUX_PANE")
	m.memPath, m.restore = memory.Path(), restore
	p := tea.NewProgram(m)
	c, err := source.Client()
	if err != nil {
		return err
	}
	defer c.Close()
	go func() {
		for {
			status := ""
			_ = source.Watch(c, func(v any) {
				recs, bad, err := record.Decode(v, m.socket)
				s := "comb live"
				switch {
				case err != nil:
					s = "comb unreadable"
				case bad > 0:
					// a session this binary cannot read is hidden: say so (the binary is older than the mod)
					s = fmt.Sprintf("%d unreadable", bad)
				}
				if s != status {
					p.Send(statusMsg(s))
					status = s
				}
				if err != nil {
					return
				}
				panes, _ := tmux.Panes(m.socket) // no pane names is still a usable view
				p.Send(snapMsg{recs, panes, time.Now()})
			})
			p.Send(statusMsg("comb reconnecting"))
			time.Sleep(time.Second) // the daemon restarted or the stream failed: watch again
		}
	}()
	// tmux names and focus change without comb hearing of it: read the panes again every second,
	// and scan panes for stuck interactive dialogs every 3 seconds.
	go func() {
		ticks := 0
		for range time.Tick(time.Second) {
			panes, err := tmux.Panes(m.socket)
			if err != nil {
				continue
			}
			p.Send(panesMsg(panes))
			ticks++
			if ticks%3 == 0 {
				found := map[string]string{}
				for id := range panes {
					if id == m.pane {
						continue
					}
					if capText, err := tmux.CapturePane(m.socket, id, 15); err == nil {
						if reason, ok := tmux.DetectDialog(capText); ok {
							found[id] = reason
						}
					}
				}
				p.Send(dialogsMsg(found))
			}
		}
	}()
	if _, err := p.Run(); err != nil {
		return err
	}
	if m.jump != "" {
		return tmux.Jump(m.socket, m.jump)
	}
	return nil
}

type panesMsg map[string]tmux.Pane
type dialogsMsg map[string]string

package tui

import (
	"os"
	"sort"
	"time"

	tea "charm.land/bubbletea/v2"

	"pulse/internal/record"
	"pulse/internal/source"
	"pulse/internal/tmux"
)

// snapMsg is every session on this server and its panes, from comb or the demo.
type snapMsg struct {
	recs  []record.Record
	panes map[string]tmux.Pane
	at    time.Time
}
type statusMsg string
type tickMsg time.Time

type model struct {
	socket string
	status string
	recs   []record.Record
	panes  map[string]tmux.Pane
	seen   map[string]Seen
	ghosts map[string]Row       // sessions that disappeared, kept for ghostFor
	folded map[string]bool      // window keys
	filter int                  // index into filters
	own    string               // this TUI's own pane, for the "this window" filter
	popup  bool                 // enter jumps and quits; a sidebar stays
	open   map[string]int       // session keys showing lanes → high-water lane count
	sel    string               // selected item key: selection follows the item, not the line
	selIdx int                  // its last line, to land near it when it goes
	offset int
	w, h   int
	now    time.Time
	jump   string // pane to switch to after the program exits
	note   string
	noteAt time.Time
	demo   *Sim
}

func newModel(socket string) *model {
	return &model{socket: socket, status: "comb connecting", seen: map[string]Seen{}, ghosts: map[string]Row{},
		folded: map[string]bool{}, open: map[string]int{}, now: time.Now(), w: 80, h: 24}
}

func tick() tea.Cmd { return tea.Tick(refresh, func(t time.Time) tea.Msg { return tickMsg(t) }) }

func (m *model) Init() tea.Cmd { return tick() }

func (m *model) rows() []Row {
	rows := Rows(m.recs, m.panes)
	for _, g := range m.ghosts {
		rows = append(rows, g)
	}
	sortRows(rows)
	return rows
}

var filters = []string{"all sessions", "this window", "needs you"}

// shown is the rows the current filter keeps.
func (m *model) shown() []Row {
	rows := m.rows()
	if m.filter == 0 {
		return rows
	}
	here, _ := windowOf(Row{Pane: m.panes[m.own]})
	var out []Row
	for _, r := range rows {
		k, _ := windowOf(r)
		if (m.filter == 1 && k == here && m.own != "") || (m.filter == 2 && needsYou(r, stale(r, m.seen, m.now))) {
			out = append(out, r)
		}
	}
	return out
}

func (m *model) items() []item { return tree(m.shown(), m.folded, m.open, m.now) }

// apply takes a new snapshot: sessions that vanished become ghosts, seq changes refresh liveness.
func (m *model) apply(s snapMsg) {
	live := map[string]bool{}
	for _, r := range s.recs {
		live[r.Session] = true
		delete(m.ghosts, r.Session)
		if v, ok := m.seen[r.Session]; !ok || v.Seq != r.Seq {
			m.seen[r.Session] = Seen{Seq: r.Seq, At: m.now}
		}
	}
	for _, r := range Rows(m.recs, m.panes) {
		if !live[r.Rec.Session] {
			r.Ended = m.now
			m.ghosts[r.Rec.Session] = r
		}
	}
	m.recs, m.panes = s.recs, s.panes
}

func (m *model) expire() {
	for id, g := range m.ghosts {
		if m.now.Sub(g.Ended) > ghostFor {
			delete(m.ghosts, id)
			delete(m.seen, id)
			delete(m.open, "s:"+id)
		}
	}
}

// cursor is the selected line, re-found by key; a vanished key lands on the nearest line.
func (m *model) cursor(items []item) int {
	for i, it := range items {
		if it.key == m.sel {
			return i
		}
	}
	i := min(m.selIdx, len(items)-1)
	for i > 0 && !items[i].selectable() {
		i--
	}
	if i >= 0 && i < len(items) {
		m.sel = items[i].key
	}
	return i
}

func (m *model) move(d int) {
	items := m.items()
	i := m.cursor(items)
	for j := i + d; j >= 0 && j < len(items); j += d {
		if items[j].selectable() {
			m.sel = items[j].key
			return
		}
	}
}

// fold closes (left) or opens (right) the selected window or session; left on a closed session
// selects its window.
func (m *model) fold(close bool) {
	items := m.items()
	i := m.cursor(items)
	if i < 0 {
		return
	}
	it := items[i]
	switch {
	case it.kind == kSession && close && !it.folded:
		delete(m.open, it.key)
	case it.kind == kSession && close:
		m.sel, _ = windowOf(it.rows[0])
	case it.kind == kSession:
		if _, ok := m.open[it.key]; !ok {
			m.open[it.key] = 0
		}
	case close:
		m.folded[it.key] = true
	default:
		delete(m.folded, it.key)
	}
}

// next selects the next session needing you: blocked, then awaiting, then unsure, longest waiting first.
func (m *model) next() {
	rank := map[string]int{"blocked": 0, "awaiting": 1, "unsure": 2}
	var want []Row
	for _, r := range Rows(m.recs, m.panes) {
		if _, ok := rank[r.Rec.State]; ok {
			want = append(want, r)
		}
	}
	if len(want) == 0 {
		m.say("nobody needs you")
		return
	}
	sort.SliceStable(want, func(i, j int) bool {
		a, b := want[i].Rec, want[j].Rec
		if rank[a.State] != rank[b.State] {
			return rank[a.State] < rank[b.State]
		}
		return a.Since < b.Since
	})
	k := 0
	for i, r := range want {
		if "s:"+r.Rec.Session == m.sel {
			k = (i + 1) % len(want)
		}
	}
	r := want[k]
	wk, _ := windowOf(r)
	delete(m.folded, wk)
	if m.filter == 1 {
		m.filter = 0 // it may be in another window
	}
	m.sel = "s:" + r.Rec.Session
}

func (m *model) say(s string) { m.note, m.noteAt = s, m.now }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		m.now = time.Time(msg)
		if m.demo != nil {
			m.apply(m.demo.Step(m.now))
		}
		m.expire()
		if m.note != "" && m.now.Sub(m.noteAt) > 3*time.Second {
			m.note = ""
		}
		return m, tick()
	case statusMsg:
		m.status = string(msg)
	case snapMsg:
		m.now = msg.at
		m.apply(msg)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "left", "h":
			m.fold(true)
		case "right", "l", "space":
			m.fold(false)
		case "n", "tab":
			m.next()
		case "f":
			m.filter = (m.filter + 1) % len(filters)
		case "enter":
			items := m.items()
			i := m.cursor(items)
			if i < 0 {
				break
			}
			it := items[i]
			if it.kind != kSession {
				if it.folded {
					delete(m.folded, it.key)
				} else {
					m.folded[it.key] = true
				}
				break
			}
			if !it.rows[0].Ended.IsZero() {
				m.say("that session has ended")
				break
			}
			if m.demo != nil {
				m.say("demo: would jump to " + Name(it.rows[0]))
				break
			}
			if m.popup {
				m.jump = it.rows[0].Rec.Tmux.Pane
				return m, tea.Quit
			}
			if err := tmux.Jump(m.socket, it.rows[0].Rec.Tmux.Pane); err != nil {
				m.say("jump failed: " + err.Error())
			}
		}
	}
	return m, nil
}

func (m *model) View() tea.View {
	items := m.items()
	i := m.cursor(items)
	m.selIdx = max(i, 0)
	v := View{Items: items, Sel: i, Seen: m.seen, Now: m.now, W: m.w, H: m.h, Status: m.status,
		Filter: filters[m.filter], Note: m.note, AllRows: m.rows()}
	list, first, n := List(v, max(m.w, 24))
	room := max(m.h, 6) - Chrome
	if first < m.offset {
		m.offset = first
	}
	if first+n > m.offset+room {
		m.offset = first + n - room
	}
	m.offset = max(0, min(m.offset, len(list)-room))
	v.Offset = m.offset
	tv := tea.NewView(Render(v))
	tv.AltScreen = true
	return tv
}

// Run shows the list until q. Enter moves this client to the chosen pane; as a popup it then quits.
// With demo, simulated sessions stand in for comb.
func Run(demo, popup bool) error {
	m := newModel(record.Socket(os.Getenv("TMUX")))
	m.own, m.popup = os.Getenv("TMUX_PANE"), popup
	if demo {
		m.demo, m.status = NewSim(time.Now()), "demo"
		m.own = "%101" // the first simulated pane
		_, err := tea.NewProgram(m).Run()
		return err
	}
	p := tea.NewProgram(m)
	c, err := source.Client()
	if err != nil {
		return err
	}
	defer c.Close()
	go func() {
		for {
			first := true
			_ = source.Watch(c, func(v any) {
				if first {
					p.Send(statusMsg("comb live"))
					first = false
				}
				recs, err := record.Decode(v, m.socket)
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
	if _, err := p.Run(); err != nil {
		return err
	}
	if m.jump != "" {
		return tmux.Jump(m.socket, m.jump)
	}
	return nil
}

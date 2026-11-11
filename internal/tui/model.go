package tui

import (
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"pulse/internal/record"
	"pulse/internal/source"
	"pulse/internal/tmux"
)

type frameMsg struct{ v any }
type tickMsg time.Time

type model struct {
	socket string
	rows   []Row
	seen   map[string]Seen
	cursor int
	width  int
	now    time.Time
	jump   string // pane to switch to after the program exits
}

func tick() tea.Cmd { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

func (m *model) Init() tea.Cmd { return tick() }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tickMsg:
		m.now = time.Time(msg)
		return m, tick()
	case frameMsg:
		m.now = time.Now()
		recs, err := record.Decode(msg.v, m.socket)
		if err != nil {
			return m, nil
		}
		panes, _ := tmux.Panes(m.socket) // no pane names is still a usable view
		m.rows = Rows(recs, panes)
		for _, r := range recs {
			if s, ok := m.seen[r.Session]; !ok || s.Seq != r.Seq {
				m.seen[r.Session] = Seen{Seq: r.Seq, At: m.now}
			}
		}
		m.cursor = min(m.cursor, max(0, len(m.rows)-1))
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up", "k":
			m.cursor = max(0, m.cursor-1)
		case "down", "j":
			m.cursor = min(len(m.rows)-1, m.cursor+1)
		case "enter":
			if m.cursor < len(m.rows) {
				m.jump = m.rows[m.cursor].Rec.Tmux.Pane
			}
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *model) View() tea.View {
	return tea.NewView(Render(m.rows, m.seen, m.now, m.cursor, max(m.width, 60)))
}

// Run shows the popup until q or enter; enter then moves this client to the chosen pane.
func Run() error {
	m := &model{socket: record.Socket(os.Getenv("TMUX")), seen: map[string]Seen{}, now: time.Now(), width: 80}
	p := tea.NewProgram(m)
	c, err := source.Client()
	if err != nil {
		return err
	}
	defer c.Close()
	go func() {
		for {
			_ = source.Watch(c, func(v any) { p.Send(frameMsg{v}) })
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

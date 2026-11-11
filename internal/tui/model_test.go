package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestModelFrameAndJump(t *testing.T) {
	m := &model{socket: "/no/such/sock", seen: map[string]Seen{}, now: time.Now(), width: 80}
	rec := func(id, pane string, seq float64) map[string]any {
		return map[string]any{"session": id, "state": "awaiting", "seq": seq,
			"tmux": map[string]any{"socket": "/no/such/sock", "pane": pane}}
	}
	frame := map[string]any{
		"a": rec("a", "%1", 3),
		"b": rec("b", "%2", 4),
		"x": map[string]any{"session": "x", "tmux": map[string]any{"socket": "/other", "pane": "%9"}},
	}
	m.Update(frameMsg{frame}) // tmux.Panes fails: no server at that socket
	if len(m.rows) != 2 || m.seen["a"].Seq != 3 || m.seen["b"].Seq != 4 {
		t.Fatalf("rows=%d seen=%v", len(m.rows), m.seen)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.cursor != 1 {
		t.Fatalf("cursor %d", m.cursor)
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.jump != "%2" || cmd == nil {
		t.Fatalf("jump %q cmd %v", m.jump, cmd)
	}
}

package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"pulse/internal/record"
	"pulse/internal/tmux"
)

func snap(states ...string) snapMsg {
	panes := map[string]tmux.Pane{}
	var recs []record.Record
	for i, st := range states {
		id := string(rune('a' + i))
		pane := "%" + id
		panes[pane] = tmux.Pane{ID: pane, Session: "dev", Window: 1, WindowName: "w", Name: "cc-" + id}
		recs = append(recs, record.Record{Session: id, State: st, Seq: 1, Since: t0.UnixMilli() - int64(i)*1000,
			Tmux: &record.Tmux{Socket: "s", Pane: pane}})
	}
	return snapMsg{recs, panes, t0}
}

func key(m *model, k rune) { m.Update(tea.KeyPressMsg{Code: k}) }

func TestSelectionFollowsTheSessionAndGhostsLinger(t *testing.T) {
	m := newModel("s")
	m.now = t0
	m.Update(snap("working", "awaiting", "blocked"))
	key(m, tea.KeyDown) // a
	key(m, tea.KeyDown) // b
	if m.sel != "s:b" {
		t.Fatalf("sel %q", m.sel)
	}
	key(m, tea.KeyRight) // open b's lanes
	if _, ok := m.open["s:b"]; !ok {
		t.Fatal("b not open")
	}
	// a ends: it stays as a ghost, and the selection stays on b
	s := snap("working", "awaiting", "blocked")
	s.recs = s.recs[1:]
	m.Update(s)
	if len(m.rows()) != 3 || m.ghosts["a"].Ended.IsZero() {
		t.Fatalf("ghost missing: %+v", m.ghosts)
	}
	m.Update(tickMsg(t0.Add(ghostFor + time.Second)))
	if len(m.rows()) != 2 || m.sel != "s:b" {
		t.Fatalf("rows %d sel %q", len(m.rows()), m.sel)
	}
}

func TestNextNeedingYouGoesBlockedFirstThenOldestWaiting(t *testing.T) {
	m := newModel("s")
	m.now = t0
	m.Update(snap("awaiting", "working", "blocked", "awaiting"))
	m.folded["w:dev:1"] = true
	var got []string
	for range 4 {
		key(m, 'n')
		got = append(got, m.sel)
	}
	want := []string{"s:c", "s:d", "s:a", "s:c"} // d has waited longer than a
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	if m.folded["w:dev:1"] {
		t.Fatal("next should unfold the target's window")
	}
}

func TestEnterJumps(t *testing.T) {
	m := newModel("s")
	m.Update(snap("awaiting"))
	m.sel, m.popup = "s:a", true
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.jump != "%a" || cmd == nil {
		t.Fatalf("jump %q", m.jump)
	}
}

func TestFilterCyclesAllThisWindowNeedsYou(t *testing.T) {
	m := newModel("s")
	m.now = t0
	s := snap("working", "awaiting", "blocked")
	other := s.panes["%c"]
	other.Window = 2
	s.panes["%c"] = other
	m.Update(s)
	m.own = "%a"
	got := func() (ids []string) {
		for _, r := range m.shown() {
			ids = append(ids, r.Rec.Session)
		}
		return ids
	}
	if len(got()) != 3 {
		t.Fatalf("all: %v", got())
	}
	key(m, 'f')
	if g := got(); len(g) != 2 || g[0] != "a" || g[1] != "b" {
		t.Fatalf("this window: %v", g)
	}
	key(m, 'f')
	if g := got(); len(g) != 2 || g[0] != "b" || g[1] != "c" {
		t.Fatalf("needs you: %v", g)
	}
}

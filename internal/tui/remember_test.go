package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"pulse/internal/memory"
	"pulse/internal/record"
	"pulse/internal/tmux"
)

func TestASessionThatVanishesIsRememberedAndCanBeForgotten(t *testing.T) {
	m := newModel("s")
	m.memPath = filepath.Join(t.TempDir(), "memory.json")
	a := row("awaiting", func(r *record.Record) { r.Session = "a"; r.Tmux.Pane = "%1"; r.Cwd = "/w/a"; r.Title = "fix it" }).Rec
	b := row("working", func(r *record.Record) { r.Session = "b"; r.Tmux.Pane = "%2"; r.Cwd = "/w/b" }).Rec
	panes := map[string]tmux.Pane{
		"%1": {ID: "%1", Session: "work", Window: 1, WindowName: "pulse", Index: 0, Layout: "L"},
		"%2": {ID: "%2", Session: "work", Window: 1, WindowName: "pulse", Index: 1, Layout: "L"},
	}
	m.apply(snapMsg{recs: []record.Record{a, b}, panes: panes, at: t0})
	if len(m.remembered) != 0 {
		t.Fatalf("live sessions are not remembered: %+v", m.remembered)
	}
	m.apply(snapMsg{recs: nil, panes: nil, at: t0}) // the server crashed
	if len(m.remembered) != 2 {
		t.Fatalf("%+v", m.remembered)
	}
	if s := ansi.Strip(m.Render()); !strings.Contains(s, "remembered") || !strings.Contains(s, "work:1 pulse · 2 agents") || !strings.Contains(s, "fix it") {
		t.Fatalf("render:\n%s", s)
	}
	m.sel = memSel + "a"
	ws := rebuilds(scope(m.remembered, m.remembered[0], "window"), m.remembered, memory.Load(m.memPath))
	if len(ws) != 1 || ws[0].Layout != "L" || len(ws[0].Panes) != 2 || ws[0].Panes[0].Command != "claude --resume a" || ws[0].Panes[1].Cwd != "/w/b" {
		t.Fatalf("%+v", ws)
	}
	m.act(false, "agent")
	if got := memory.Load(m.memPath).Agents; len(got) != 1 || got["b"].Session != "b" || len(m.remembered) != 1 {
		t.Fatalf("forgot a: %+v / %+v", got, m.remembered)
	}
}

func TestAWholeWindowComesBackPaneForPane(t *testing.T) {
	mem := memory.Load("")
	mem.Layouts["work:1"] = "L"
	mem.Slots["work:1"] = []memory.Slot{
		{Index: 1, ID: "%1", Cwd: "/s", Command: "pulse tui --sidebar 44", Sidebar: true},
		{Index: 2, ID: "%2", Cwd: "/w/a"},
		{Index: 3, ID: "%3", Cwd: "/sh"},
		{Index: 4, ID: "%4", Cwd: "/w/b"},
	}
	as := []memory.Agent{
		{Session: "b", TmuxSess: "work", Window: 1, Pane: 4, PaneID: "%4", Cwd: "/w/b"},
		{Session: "a", TmuxSess: "work", Window: 1, Pane: 2, PaneID: "%2", Cwd: "/w/a"},
	}
	ws := rebuilds(as, as, mem)
	p := ws[0].Panes
	if len(ws) != 1 || ws[0].Layout != "L" || len(p) != 4 || !p[0].Sidebar || p[1].Command != "claude --resume a" ||
		p[2].Command != "" || p[2].Cwd != "/sh" || p[3].Command != "claude --resume b" {
		t.Fatalf("%+v", ws)
	}
	// only part of the window: just its agents, under tmux's own layout
	ws = rebuilds(as[:1], as, mem)
	if len(ws[0].Panes) != 1 || ws[0].Layout != "" {
		t.Fatalf("%+v", ws)
	}
}

func TestFocusingTheSidebarKeepsTheSelection(t *testing.T) {
	m := newModel("s")
	m.pane = "%9"
	a := row("awaiting", func(r *record.Record) { r.Session = "a"; r.Tmux.Pane = "%1" }).Rec
	b := row("awaiting", func(r *record.Record) { r.Session = "b"; r.Tmux.Pane = "%5" }).Rec
	panes := func(active string) map[string]tmux.Pane {
		ps := map[string]tmux.Pane{
			"%1": {ID: "%1", Session: "work", Window: 1, Index: 1},
			"%5": {ID: "%5", Session: "work", Window: 3, Index: 2, WindowActive: true},
			"%9": {ID: "%9", Session: "work", Window: 3, Index: 1, WindowActive: true},
		}
		p := ps[active]
		p.Active = true
		ps[active] = p
		return ps
	}
	m.apply(snapMsg{recs: []record.Record{a, b}, panes: panes("%5"), at: t0})
	if m.sel != "b" {
		t.Fatalf("follows the person to b: %q", m.sel)
	}
	m.Update(panesMsg(panes("%9"))) // the person focuses the sidebar
	if m.sel != "b" {
		t.Fatalf("stays on b, not window 1: %q", m.sel)
	}
}

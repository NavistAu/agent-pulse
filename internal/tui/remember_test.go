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
	if s := ansi.Strip(m.Render()); !strings.Contains(s, "remembered") || !strings.Contains(s, "work:1.0 pulse") {
		t.Fatalf("render:\n%s", s)
	}
	m.sel = memSel + "a"
	ws := rebuilds(scope(m.remembered, m.remembered[0], "window"), memory.Load(m.memPath).Layouts)
	if len(ws) != 1 || ws[0].Layout != "L" || len(ws[0].Panes) != 2 || ws[0].Panes[0].Command != "claude --resume a" || ws[0].Panes[1].Cwd != "/w/b" {
		t.Fatalf("%+v", ws)
	}
	m.act(false, "agent")
	if got := memory.Load(m.memPath).Agents; len(got) != 1 || got["b"].Session != "b" || len(m.remembered) != 1 {
		t.Fatalf("forgot a: %+v / %+v", got, m.remembered)
	}
}

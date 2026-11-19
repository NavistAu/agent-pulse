package memory

import (
	"path/filepath"
	"testing"
	"time"

	"pulse/internal/record"
	"pulse/internal/tmux"
)

var t0 = time.Date(2026, 11, 19, 12, 0, 30, 0, time.UTC)

func rec(id, pane string) record.Record {
	return record.Record{Session: id, State: "awaiting", Cwd: "/w/" + id, Title: "t " + id, Tmux: &record.Tmux{Socket: "s", Pane: pane}}
}

var panes = map[string]tmux.Pane{
	"%1": {ID: "%1", Session: "work", Window: 1, WindowName: "pulse", Index: 0, Layout: "L1"},
	"%2": {ID: "%2", Session: "work", Window: 1, WindowName: "pulse", Index: 1, Layout: "L1"},
}

func TestNoteRemembersAndRemembersWhatVanished(t *testing.T) {
	m := Load(filepath.Join(t.TempDir(), "none.json"))
	Note(m, []record.Record{rec("a", "%1"), rec("b", "%2"), rec("off", "%9")}, panes, t0)
	if len(m.Agents) != 2 || m.Layouts["work:1"] != "L1" || m.Agents["a"].Cwd != "/w/a" || m.Agents["a"].Seen != t0.Truncate(time.Minute).UnixMilli() {
		t.Fatalf("%+v", m)
	}
	// the server crashed: no records, no panes
	if got := Remembered(m, nil, nil); len(got) != 2 || got[0].Session != "a" || got[1].Session != "b" {
		t.Fatalf("%+v", got)
	}
	if got := Remembered(m, []record.Record{rec("a", "%1")}, panes); len(got) != 1 || got[0].Session != "b" {
		t.Fatalf("live ones are not remembered: %+v", got)
	}
}

func TestNoteForgetsOldAndReplacedEntries(t *testing.T) {
	m := Load("")
	Note(m, []record.Record{rec("a", "%1"), rec("b", "%2")}, panes, t0)
	Note(m, []record.Record{rec("c", "%2")}, panes, t0.Add(time.Minute)) // c now holds b's pane
	if _, ok := m.Agents["b"]; ok {
		t.Fatal("b was replaced")
	}
	Note(m, nil, nil, t0.Add(Keep+time.Hour))
	if len(m.Agents) != 0 || len(m.Layouts) != 0 {
		t.Fatalf("%+v", m)
	}
}

func TestRememberedPutsAReopenedSessionFirst(t *testing.T) {
	m := Load("")
	m.Agents["x"] = Agent{Session: "x", TmuxSess: "alpha"}
	m.Agents["y"] = Agent{Session: "y", TmuxSess: "work"}
	got := Remembered(m, nil, map[string]tmux.Pane{"%5": {Session: "work"}})
	if got[0].Session != "y" {
		t.Fatalf("%+v", got)
	}
}

func TestSaveThenLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d", "memory.json")
	m := Load(p)
	Note(m, []record.Record{rec("a", "%1")}, panes, t0)
	if err := Save(p, m); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, m); err != nil { // unchanged: no write
		t.Fatal(err)
	}
	if got := Load(p); got.Agents["a"].TmuxSess != "work" || got.Layouts["work:1"] != "L1" {
		t.Fatalf("%+v", got)
	}
}

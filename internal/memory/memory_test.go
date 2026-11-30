package memory

import (
	"os"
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
	Note(m, []record.Record{rec("a", "%1"), rec("b", "%2"), rec("off", "%9")}, panes, nil, t0)
	if len(m.Agents) != 2 || m.Layouts["work:1"] != "L1" || m.Agents["a"].Cwd != "/w/a" || m.Agents["a"].Seen != t0.Truncate(time.Minute).UnixMilli() {
		t.Fatalf("%+v", m)
	}
	// the server crashed: no records, no panes
	if got := Remembered(m, nil); len(got) != 2 || got[0].Session != "a" || got[1].Session != "b" {
		t.Fatalf("%+v", got)
	}
	if got := Remembered(m, []record.Record{rec("a", "%1")}); len(got) != 1 || got[0].Session != "b" {
		t.Fatalf("live ones are not remembered: %+v", got)
	}
}

func TestNoteForgetsOldAndReplacedEntries(t *testing.T) {
	m := Load("")
	Note(m, []record.Record{rec("a", "%1"), rec("b", "%2")}, panes, nil, t0)
	Note(m, []record.Record{rec("c", "%2")}, panes, nil, t0.Add(time.Minute)) // c now holds b's pane
	if _, ok := m.Agents["b"]; ok {
		t.Fatal("b was replaced")
	}
	Note(m, nil, nil, nil, t0.Add(Keep+time.Hour))
	if len(m.Agents) != 0 || len(m.Layouts) != 0 {
		t.Fatalf("%+v", m)
	}
}

func TestRememberedHoldsStillWhateverExists(t *testing.T) {
	m := Load("")
	m.Agents["x"] = Agent{Session: "x", TmuxSess: "work", Window: 2}
	m.Agents["y"] = Agent{Session: "y", TmuxSess: "alpha", Window: 1}
	m.Agents["z"] = Agent{Session: "z", TmuxSess: "work", Window: 2, Seen: 5} // same pane, newer
	for range 20 {                                                            // map order varies; the list must not
		if got := Remembered(m, nil); got[0].Session != "y" || got[1].Session != "z" || got[2].Session != "x" {
			t.Fatalf("%+v", got)
		}
	}
}

func TestNoteForgetsASessionEndedOnPurpose(t *testing.T) {
	m := Load("")
	Note(m, []record.Record{rec("a", "%1"), rec("b", "%2")}, panes, nil, t0)
	seen := m.Agents["a"].Seen
	Note(m, nil, nil, map[string]int64{"a": seen + 1000, "b": seen - 1}, t0.Add(time.Minute))
	if _, ok := m.Agents["a"]; ok {
		t.Fatal("a exited: forgotten")
	}
	if _, ok := m.Agents["b"]; !ok {
		t.Fatal("b's exit is older than its last sighting (resumed since): kept")
	}
}

func TestNoteKeepsEveryPaneOfTheWindow(t *testing.T) {
	ps := map[string]tmux.Pane{
		"%1": {ID: "%1", Session: "work", Window: 1, Index: 1, Cwd: "/s", Sidebar: true, Start: "pulse tui --sidebar 44"},
		"%2": {ID: "%2", Session: "work", Window: 1, Index: 2, Cwd: "/w/a"},
		"%3": {ID: "%3", Session: "work", Window: 1, Index: 3, Cwd: "/sh", Start: "zsh"},
		"%4": {ID: "%4", Session: "work", Window: 1, Index: 4, Cwd: "/w/b", Tag: "builder"},
	}
	m := Load("")
	Note(m, []record.Record{rec("a", "%2"), rec("b", "%4")}, ps, nil, t0)
	got := m.Slots["work:1"]
	if len(got) != 4 || got[0].Command != "pulse tui --sidebar 44" || !got[0].Sidebar || got[2].Command != "" || got[3].ID != "%4" {
		t.Fatalf("%+v", got)
	}
	if m.Agents["b"].Name != "builder" {
		t.Fatalf("%+v", m.Agents["b"])
	}
}

func TestAboutReadsTheLastTitleAndPrompt(t *testing.T) {
	b := []byte(`{"type":"ai-title","aiTitle":"old"}
{"type":"user","message":"x"}
{"type":"last-prompt","lastPrompt":"fix the list","sessionId":"s"}
{"type":"ai-title","aiTitle":"Pulse remembered sessions bugs","sessionId":"s"}
{"type":"last-prompt","lastPrompt":"The pulse plugin sent a message: pulse handover: this session…"}
{"type":"last-prompt","lastPrompt":"`)
	if a := about(b); a.Topic != "Pulse remembered sessions bugs" || a.Last != "fix the list" {
		t.Fatalf("%+v", a)
	}
}

func TestExitedReadsMarks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "s1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Exited(dir, time.Now()); got["s1"] == 0 || len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	if got := Exited(filepath.Join(dir, "none"), time.Now()); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestSaveThenLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d", "memory.json")
	m := Load(p)
	Note(m, []record.Record{rec("a", "%1")}, panes, nil, t0)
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

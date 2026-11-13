package tmux

import "testing"

func TestParsePanes(t *testing.T) {
	out := "%1\tmain\t1\tclaude\t0\t1\t0\t\t\n%20\tmain\t2\tpulse test\t1\t0\t1\tpulse-cc1\treview\n\n"
	got := parsePanes(out)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	p := got["%20"]
	want := Pane{ID: "%20", Session: "main", Window: 2, WindowName: "pulse test", Index: 1, WindowActive: true, Name: "pulse-cc1", Tag: "review"}
	if p != want || !got["%1"].Active || got["%1"].Name != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseWindows(t *testing.T) {
	out := "@1\t1\t%1\t\t11\n@1\t1\t%9\t1\t11\n@2\t2\t%3\t\t01\n"
	ws := parseWindows(out)
	if len(ws) != 2 || ws[0].ID != "@1" || len(ws[0].Sidebars) != 1 || ws[0].Sidebars[0] != "%9" || !ws[0].Active || ws[1].Active {
		t.Fatalf("got %+v", ws)
	}
}

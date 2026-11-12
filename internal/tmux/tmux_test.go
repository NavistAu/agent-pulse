package tmux

import "testing"

func TestParsePanes(t *testing.T) {
	out := "%1\tmain\t1\tclaude\t\n%20\tmain\t2\tpulse test\tpulse-cc1\n\n"
	got := parsePanes(out)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	p := got["%20"]
	if p.Session != "main" || p.Window != 2 || p.WindowName != "pulse test" || p.Name != "pulse-cc1" || got["%1"].Name != "" {
		t.Fatalf("got %+v", p)
	}
}

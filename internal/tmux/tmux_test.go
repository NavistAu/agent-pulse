package tmux

import "testing"

func TestParsePanes(t *testing.T) {
	out := "%1\tmain\t1\tclaude\n%20\tmain\t2\tpulse test\n\n"
	got := parsePanes(out)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	p := got["%20"]
	if p.Session != "main" || p.Window != 2 || p.WindowName != "pulse test" {
		t.Fatalf("got %+v", p)
	}
}

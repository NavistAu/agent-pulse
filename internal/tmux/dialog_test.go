package tmux

import "testing"

func TestDetectDialog(t *testing.T) {
	cases := []struct {
		name string
		pane string
		want string
		ok   bool
	}{
		{
			name: "claude permission dialog",
			pane: "Bash command\n  rm -rf build/\nDo you want to proceed?\n❯ 1. Yes\n  2. No\nEsc to cancel",
			want: "permission dialog",
			ok:   true,
		},
		{
			name: "agy tool approval menu",
			pane: "Run command: git push\n  Allow once\n  Always allow\n  Deny\nEnter to confirm · Esc to cancel",
			want: "permission dialog",
			ok:   true,
		},
		{
			name: "interactive question menu",
			pane: "Which environment should we target?\n❯ 1. Staging\n  2. Production\n  3. Type something.\nEnter to select · ↑/↓ to navigate · Esc to cancel",
			want: "question dialog",
			ok:   true,
		},
		{
			name: "sudo password prompt",
			pane: "running deploy...\n[sudo] password for alice:\nPassword:",
			want: "auth prompt",
			ok:   true,
		},
		{
			name: "cli y/N prompt",
			pane: "Overwrite existing config.toml? [y/N]",
			want: "confirmation prompt",
			ok:   true,
		},
		{
			name: "press enter prompt",
			pane: "Opened browser for login. Press Enter to continue...",
			want: "waiting for Enter",
			ok:   true,
		},
		{
			name: "normal test output does not false positive",
			pane: "=== RUN TestApplyEvent\n--- PASS: TestApplyEvent (0.00s)\nPASS\nok pulse/internal/agy 0.015s",
			want: "",
			ok:   false,
		},
		{
			name: "normal code mentioning password does not false positive",
			pane: `func check(password string) bool { return password != "" }`,
			want: "",
			ok:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := DetectDialog(tc.pane)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("DetectDialog = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

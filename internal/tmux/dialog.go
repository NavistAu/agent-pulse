package tmux

import (
	"os/exec"
	"strconv"
	"strings"
)

// CapturePane returns the last n lines of a tmux pane's visible contents.
func CapturePane(socket, pane string, lines int) (string, error) {
	if pane == "" {
		return "", nil
	}
	if lines <= 0 {
		lines = 15
	}
	args := []string{}
	if socket != "" {
		args = append(args, "-S", socket)
	}
	args = append(args, "capture-pane", "-p", "-t", pane, "-S", "-"+strconv.Itoa(lines))
	out, err := exec.Command("tmux", args...).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// DetectDialog inspects the bottom lines of a captured tmux pane and reports whether an
// interactive dialog (permission prompt, TUI question menu, auth prompt, or [y/N] confirmation)
// is currently blocking the pane.
func DetectDialog(captured string) (string, bool) {
	rawLines := strings.Split(captured, "\n")
	var lines []string
	for _, l := range rawLines {
		if t := strings.TrimSpace(l); t != "" {
			lines = append(lines, t)
		}
	}
	if len(lines) == 0 {
		return "", false
	}
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}

	joined := strings.ToLower(strings.Join(lines, "\n"))

	// 1. Explicit permission / confirmation headers from Claude Code or agy TUI dialogs.
	for _, phrase := range []string{
		"do you want to proceed?",
		"do you want to make this edit",
		"do you want to run this command",
		"requesting permission for:",
		"run this command?",
		"allow this tool",
		"confirm tool execution",
		"tool confirmation",
		"approve this action",
	} {
		if strings.Contains(joined, phrase) {
			return "permission dialog", true
		}
	}

	// 2. TUI menu footer + option cues (require >=2 independent cues to avoid false positives on code/logs).
	permCues := 0
	for _, cue := range []string{"allow once", "always allow", "allow for this session", "deny", "approve", "reject"} {
		if strings.Contains(joined, cue) {
			permCues++
		}
	}
	navCues := 0
	for _, cue := range []string{"esc to cancel", "enter to confirm", "enter to select", "↑/↓ to navigate", "type something"} {
		if strings.Contains(joined, cue) {
			navCues++
		}
	}
	if permCues >= 2 && navCues >= 1 {
		return "permission dialog", true
	}
	if navCues >= 2 {
		return "question dialog", true
	}

	// 3. Interactive CLI prompt sitting on the very last non-empty line.
	last := strings.ToLower(lines[len(lines)-1])
	for _, suffix := range []string{
		"password:",
		"passphrase:",
		"one-time code:",
		"verification code:",
		"otp:",
		"enter pin:",
	} {
		if strings.HasSuffix(last, suffix) {
			return "auth prompt", true
		}
	}
	trimmedEnd := strings.TrimRight(last, " :?")
	for _, suffix := range []string{"[y/n]", "(y/n)", "[yes/no]", "(yes/no)"} {
		if strings.HasSuffix(trimmedEnd, suffix) {
			return "confirmation prompt", true
		}
	}
	if strings.Contains(last, "press enter to continue") || strings.Contains(last, "press any key to continue") {
		return "waiting for Enter", true
	}

	return "", false
}

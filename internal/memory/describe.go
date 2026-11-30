package memory

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// About is what a session was doing, from its transcript: Claude Code's own title for it and the
// person's last prompt. Empty when the transcript is gone or says neither.
type About struct{ Topic, Last string }

// tail is how much of a transcript's end is read: Claude Code appends both lines again often.
const tail = 512 << 10

// Describe reads the end of session's transcript under the Claude config dir (projects/*/<id>.jsonl).
// shortcut: the transcript's line types are Claude Code's, not an API; read the engine's once it has one.
func Describe(session string) About {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", session+".jsonl"))
	if len(paths) == 0 {
		return About{}
	}
	f, err := os.Open(paths[0])
	if err != nil {
		return About{}
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > tail {
		f.Seek(info.Size()-tail, io.SeekStart)
	}
	b, _ := io.ReadAll(f)
	return about(b)
}

// about finds the last ai-title and last-prompt lines in a transcript's text.
func about(b []byte) About {
	var a About
	for _, line := range bytes.Split(b, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"type":"ai-title"`)) && !bytes.Contains(line, []byte(`"type":"last-prompt"`)) {
			continue
		}
		var v struct {
			Type, AiTitle, LastPrompt string
		}
		if json.Unmarshal(line, &v) != nil {
			continue
		}
		switch {
		case v.Type == "ai-title" && v.AiTitle != "":
			a.Topic = v.AiTitle
		case v.Type == "last-prompt" && v.LastPrompt != "" && !strings.Contains(v.LastPrompt, "pulse keepalive:") && !strings.Contains(v.LastPrompt, "pulse handover:"): // pulse's own turns say nothing of the work
			a.Last = v.LastPrompt
		}
	}
	return a
}

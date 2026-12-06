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

// Describe reads the end of session's transcript under the Claude config dir (projects/*/<id>.jsonl)
// or Antigravity CLI's brain dir (~/.gemini/antigravity-cli/brain/<id>/.system_generated/logs/transcript.jsonl).
// shortcut: the transcript's line types are the host's, not an API; read the engine's once it has one.
func Describe(session string) About {
	home, _ := os.UserHomeDir()
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home, ".claude")
	}
	if paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", session+".jsonl")); len(paths) > 0 {
		if b := readTail(paths[0]); len(b) > 0 {
			return about(b)
		}
	}
	agyPath := filepath.Join(home, ".gemini", "antigravity-cli", "brain", session, ".system_generated", "logs", "transcript.jsonl")
	if b := readTail(agyPath); len(b) > 0 {
		return aboutAgy(b)
	}
	return About{}
}

func readTail(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > tail {
		f.Seek(info.Size()-tail, io.SeekStart)
	}
	b, _ := io.ReadAll(f)
	return b
}

// aboutAgy extracts the last USER_INPUT prompt from an Antigravity CLI transcript.
func aboutAgy(b []byte) About {
	var a About
	for _, line := range bytes.Split(b, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"USER_INPUT"`)) {
			continue
		}
		var v struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		}
		if json.Unmarshal(line, &v) != nil || v.Type != "USER_INPUT" {
			continue
		}
		text := v.Content
		if s := strings.Index(text, "<USER_REQUEST>"); s >= 0 {
			text = text[s+len("<USER_REQUEST>"):]
			if e := strings.Index(text, "</USER_REQUEST>"); e >= 0 {
				text = text[:e]
			}
		}
		if text = strings.TrimSpace(text); text != "" {
			a.Last = text
		}
	}
	return a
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

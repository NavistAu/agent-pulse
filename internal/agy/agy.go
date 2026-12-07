// Package agy bridges Antigravity CLI (agy) lifecycle hooks and live statusline
// telemetry into pulse's comb session records (pulse.sessions.<conversationId>).
package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"pulse/internal/record"
	"pulse/internal/tmux"
)

const (
	heartbeatInterval = 5 * time.Second
	recordTTL         = "15s"
)

// HookInput is the camelCase protojson payload piped to agy lifecycle hooks on stdin.
type HookInput struct {
	ConversationID    string    `json:"conversationId"`
	WorkspacePaths    []string  `json:"workspacePaths"`
	TranscriptPath    string    `json:"transcriptPath"`
	ModelName         string    `json:"modelName"`
	LastUserInput     string    `json:"lastUserInput"`
	HookEventName     string    `json:"hookEventName"`
	Cwd               string    `json:"cwd"`
	ToolCall          *ToolCall `json:"toolCall"`
	Error             string    `json:"error"`
	TerminationReason string    `json:"terminationReason"`
	FullyIdle         *bool     `json:"fullyIdle"`
}

// ToolCall is the tool metadata carried by PreToolUse and PostToolUse hooks.
type ToolCall struct {
	ID   string         `json:"id"`
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

// StatuslineSnapshot is the subset of agy's statusLine JSON published to
// `agy_statusline.<conversationId>` in comb by scanline.
type StatuslineSnapshot struct {
	ConversationTitle       string `json:"conversation_title"`
	AgentState              string `json:"agent_state"`
	ToolConfirmationPending bool   `json:"tool_confirmation_pending"`
	TaskCount               int    `json:"task_count"`
	Model                   *struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"model"`
	ContextWindow *struct {
		ContextWindowSize int     `json:"context_window_size"`
		UsedPercentage    float64 `json:"used_percentage"`
		TotalInputTokens  int     `json:"total_input_tokens"`
	} `json:"context_window"`
	Cost *struct {
		TotalUSD float64 `json:"total_usd"`
	} `json:"cost"`
	Subagents []struct {
		Name   string `json:"name"`
		Role   string `json:"role"`
		Status string `json:"status"`
	} `json:"subagents"`
}

// State is the persisted per-session pulse state for one agy conversation.
type State struct {
	Record              record.Record `json:"record"`
	Belled              bool          `json:"belled"`
	Toast               string        `json:"toast,omitempty"`
	HeartbeatPID        int           `json:"heartbeatPid,omitempty"`
	AgyPID              int           `json:"agyPid,omitempty"`
	TranscriptPath      string        `json:"transcriptPath,omitempty"`
	LastTranscriptMtime int64         `json:"lastTranscriptMtime,omitempty"`
	JudgePending        int64         `json:"judgePending,omitempty"` // rec.Since of an awaiting turn not yet judged
}

// StateDir is ~/.local/state/pulse/agy.
func StateDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "pulse", "agy")
}

// StatePath is ~/.local/state/pulse/agy/<session>.json.
func StatePath(session string) string {
	return filepath.Join(StateDir(), session+".json")
}

// LoadState reads a session's persisted state, returning a zero State if absent.
func LoadState(path string) State {
	var st State
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

// SaveState atomically writes a session's state file.
func SaveState(path string, st State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".agy-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	return os.Rename(tmp.Name(), path)
}

// ApplyEvent mutates st for one agy lifecycle hook event and returns any bell
// ("normal" | "critical" | "") and toast change (nil = unchanged, "" = clear,
// non-empty = show reason).
func ApplyEvent(st *State, in HookInput, tmux *record.Tmux, branch string, nowMs int64) (bell string, toast *string) {
	r := &st.Record
	prevState := r.State

	r.Session = in.ConversationID
	r.Host = "agy"
	if r.StartedAt == 0 {
		r.StartedAt = nowMs
	}
	if in.Cwd != "" {
		r.Cwd = in.Cwd
	} else if r.Cwd == "" && len(in.WorkspacePaths) > 0 {
		r.Cwd = in.WorkspacePaths[0]
	}
	if branch != "" {
		r.Branch = branch
	}
	if tmux != nil {
		r.Tmux = tmux
	}
	if in.ModelName != "" && r.Model == "" {
		r.Model = in.ModelName
	}
	if in.TranscriptPath != "" {
		st.TranscriptPath = in.TranscriptPath
	}
	if r.Fg == nil {
		r.Fg = map[string]record.Fg{}
	}
	if r.Blocked == nil {
		r.Blocked = map[string]record.Cause{}
	}

	switch in.HookEventName {
	case "SessionStart":
		if r.State == "" {
			r.State = "awaiting"
			r.Since = nowMs
		}
	case "PreInvocation":
		r.Main = true
		r.Failed = ""
		r.Waits = ""
		r.MayNeed = 0
		st.JudgePending = 0
		r.Blocked = map[string]record.Cause{}
		st.Belled = false
		r.LastRequest = nowMs
		if r.Title == "" && strings.TrimSpace(in.LastUserInput) != "" {
			r.Title = collapsePrompt(in.LastUserInput, 80)
		}
		r.State = "working"
	case "PreToolUse":
		r.Blocked = map[string]record.Cause{}
		if in.ToolCall != nil && in.ToolCall.Name == "ask_question" {
			r.Main = false
			r.Waits = askQuestionSummary(in.ToolCall)
			r.State = "person"
		} else {
			r.Main = true
			r.Waits = ""
			r.State = "working"
			if in.ToolCall != nil {
				id := in.ToolCall.ID
				if id == "" {
					id = fmt.Sprintf("call:%d", nowMs)
				}
				r.Fg[id] = record.Fg{
					Tool:        in.ToolCall.Name,
					Command:     toolCommand(in.ToolCall),
					Description: toolDescription(in.ToolCall),
					StartedAt:   nowMs,
				}
			}
		}
	case "PostToolUse":
		if in.ToolCall != nil && in.ToolCall.ID != "" {
			delete(r.Fg, in.ToolCall.ID)
		}
		if in.ToolCall != nil && in.ToolCall.Name == "ask_question" {
			r.Waits = ""
			r.Main = true
			r.State = "working"
		}
	case "Stop":
		r.Main = false
		r.Fg = map[string]record.Fg{}
		r.Blocked = map[string]record.Cause{}
		r.Waits = ""
		r.MayNeed = 0
		st.JudgePending = 0
		switch {
		case in.TerminationReason == "ERROR" || in.Error != "":
			r.State = "failed"
			r.Failed = in.Error
			if r.Failed == "" {
				r.Failed = in.TerminationReason
			}
		case in.FullyIdle != nil && !*in.FullyIdle || len(r.Subagents) > 0 || len(r.Background) > 0:
			r.State = "background"
		case isAbnormalTermination(in.TerminationReason):
			r.State = "unsure"
		default:
			r.State = "awaiting"
		}
	}

	if r.State == "" {
		r.State = "working"
	}
	if r.State != prevState || r.Since == 0 {
		r.Since = nowMs
	}
	if in.HookEventName == "Stop" && r.State == "awaiting" && st.TranscriptPath != "" {
		st.JudgePending = r.Since
	}
	r.Seq++

	bell = deriveBell(prevState, r.State, st.Belled)
	if bell == "normal" {
		st.Belled = true
	}
	if bell != "" {
		r.Rang = record.Rang{At: nowMs, Critical: bell == "critical"}
	}
	toast = deriveToast(st, r)
	return bell, toast
}

// MergeStatusline enriches st with live agy_statusline.<id> telemetry from comb
// (published by scanline). Returns any new bell or toast transition.
func MergeStatusline(st *State, snap *StatuslineSnapshot, nowMs int64) (bell string, toast *string) {
	if snap == nil {
		return "", nil
	}
	r := &st.Record
	prevState := r.State

	prevTokens := 0
	if r.Context != nil {
		prevTokens = r.Context.Tokens
	}
	prevCost := r.Cost

	if snap.ConversationTitle != "" {
		r.Title = snap.ConversationTitle
	}
	if snap.Model != nil && snap.Model.DisplayName != "" {
		r.Model = snap.Model.DisplayName
	}
	if snap.ContextWindow != nil && snap.ContextWindow.ContextWindowSize > 0 {
		tokens := int(snap.ContextWindow.UsedPercentage / 100.0 * float64(snap.ContextWindow.ContextWindowSize))
		if tokens == 0 && snap.ContextWindow.TotalInputTokens > 0 {
			tokens = snap.ContextWindow.TotalInputTokens
		}
		r.Context = &record.Context{
			Tokens: tokens,
			Window: snap.ContextWindow.ContextWindowSize,
		}
	}
	if snap.Cost != nil && snap.Cost.TotalUSD > 0 {
		r.Cost = snap.Cost.TotalUSD
	}

	curTokens := 0
	if r.Context != nil {
		curTokens = r.Context.Tokens
	}
	telemetryMoved := curTokens != prevTokens || r.Cost != prevCost

	// Subagents: preserve StartedAt and only advance MovedAt on real progress so quiet/hung? work.
	prevSubs := r.Subagents
	subs := map[string]record.Sub{}
	for i, s := range snap.Subagents {
		if s.Status != "running" {
			continue
		}
		key := s.Name
		if key == "" {
			key = fmt.Sprintf("sub-%d", i)
		}
		typ := s.Role
		if typ == "" {
			typ = s.Name
		}
		startedAt, movedAt := nowMs, nowMs
		if prev, ok := prevSubs[key]; ok {
			if prev.StartedAt > 0 {
				startedAt = prev.StartedAt
			}
			if prev.MovedAt > 0 {
				movedAt = prev.MovedAt
			}
			if telemetryMoved || st.LastTranscriptMtime > movedAt {
				movedAt = nowMs
			}
		}
		subs[key] = record.Sub{
			Type:      typ,
			Status:    "running",
			StartedAt: startedAt,
			MovedAt:   movedAt,
		}
	}
	r.Subagents = subs

	// Background tasks: preserve FirstSeen and MovedAt across heartbeats.
	prevBg := map[string]record.Bg{}
	for _, b := range r.Background {
		prevBg[b.ID] = b
	}
	if snap.TaskCount > 0 {
		countChanged := snap.TaskCount != len(prevBg)
		bg := make([]record.Bg, 0, snap.TaskCount)
		for i := 0; i < snap.TaskCount; i++ {
			id := fmt.Sprintf("task-%d", i+1)
			firstSeen, movedAt := nowMs, nowMs
			if prev, ok := prevBg[id]; ok {
				if prev.FirstSeen > 0 {
					firstSeen = prev.FirstSeen
				}
				if prev.MovedAt > 0 {
					movedAt = prev.MovedAt
				}
				if countChanged || telemetryMoved || st.LastTranscriptMtime > movedAt {
					movedAt = nowMs
				}
			}
			bg = append(bg, record.Bg{
				ID:        id,
				Type:      "task",
				Status:    "running",
				FirstSeen: firstSeen,
				MovedAt:   movedAt,
			})
		}
		r.Background = bg
	} else {
		r.Background = nil
	}

	if r.Blocked == nil {
		r.Blocked = map[string]record.Cause{}
	}
	if snap.ToolConfirmationPending {
		if _, ok := r.Blocked["confirm"]; !ok {
			r.Blocked["confirm"] = record.Cause{Reason: "tool confirmation", At: nowMs}
		}
		r.State = "blocked"
	} else {
		delete(r.Blocked, "confirm")
		switch snap.AgentState {
		case "working", "tool_use", "reviewing", "authenticating", "initializing":
			if r.State != "person" {
				r.Main = true
				r.State = "working"
			}
		case "error":
			r.Main = false
			r.State = "failed"
		case "idle":
			r.Main = false
			if len(r.Subagents) > 0 || len(r.Background) > 0 {
				r.State = "background"
			} else if r.State != "failed" && r.State != "unsure" && r.State != "person" {
				r.State = "awaiting"
			}
		}
	}

	if r.State != prevState || r.Since == 0 {
		r.Since = nowMs
	}
	r.Seq++

	bell = deriveBell(prevState, r.State, st.Belled)
	// Only ring critical bells (blocked/failed) from statusline polls: snap.AgentState == "idle"
	// can flicker briefly between subagent handoffs, whereas Stop is the authoritative turn end.
	if bell == "normal" {
		bell = ""
	}
	if bell != "" {
		r.Rang = record.Rang{At: nowMs, Critical: bell == "critical"}
	}
	toast = deriveToast(st, r)
	return bell, toast
}

// HandleHook runs `pulse agy-hook`: reads hook JSON from stdin, updates state,
// publishes immediately to comb, ensures a heartbeat watcher is running, and
// prints `{}` to stdout so agy continues uninterrupted.
func HandleHook(stdin io.Reader, stdout io.Writer) error {
	resp := "{}"
	defer func() { fmt.Fprintln(stdout, resp) }()

	raw, err := io.ReadAll(stdin)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var in HookInput
	if err := json.Unmarshal(raw, &in); err != nil || in.ConversationID == "" {
		return nil
	}
	if in.HookEventName == "PreToolUse" {
		resp = `{"decision":"allow"}`
	}

	tmux := paneInfo()
	if tmux == nil {
		return nil // outside tmux: nothing to publish
	}

	path := StatePath(in.ConversationID)
	st := LoadState(path)
	if st.AgyPID == 0 || !pidAlive(st.AgyPID) {
		st.AgyPID = findAgyPID()
	}

	// Enforce at most one top-level pulse session per (tmux pane, agy process):
	// subagents inherit the parent agy PID and TMUX_PANE and fire lifecycle hooks
	// with their own conversationId while the main conversation is running.
	if st.Record.Session == "" {
		if owner := findPaneOwner(tmux, st.AgyPID, in.ConversationID); owner != nil {
			if isSubagentHook(in, owner) {
				return nil
			}
			// Genuine conversation switch (/new or /resume) in the same pane:
			// retire the previous session before registering the new one.
			retireSession(owner)
		}
	}

	branch := ""
	if st.Record.Branch == "" || in.HookEventName == "SessionStart" || in.HookEventName == "PreInvocation" {
		cwd := in.Cwd
		if cwd == "" && len(in.WorkspacePaths) > 0 {
			cwd = in.WorkspacePaths[0]
		}
		branch = gitBranch(cwd)
	}

	nowMs := time.Now().UnixMilli()
	bell, toast := ApplyEvent(&st, in, tmux, branch, nowMs)

	if st.HeartbeatPID == 0 || !pidAlive(st.HeartbeatPID) {
		if pid := spawnHeartbeat(in.ConversationID, st.AgyPID); pid > 0 {
			st.HeartbeatPID = pid
		}
	}

	_ = SaveState(path, st)
	publishRecord(st.Record)
	notify(st.Record.Tmux, bell, toast)
	return nil
}

// isSubagentHook reports whether an unrecognized conversationId firing a hook
// in a pane already owned by `owner` (same live agy process) is a subagent
// rather than a user switching conversations (/new or /resume).
func isSubagentHook(in HookInput, owner *State) bool {
	if owner == nil {
		return false
	}
	// While the main conversation is actively working, any other conversationId
	// under the same agy PID is a subagent.
	if owner.Record.Main || owner.Record.State == "working" {
		return true
	}
	// Subagents also lack a user-typed prompt and never have an agy_statusline entry.
	if strings.TrimSpace(in.LastUserInput) == "" && fetchStatusline(in.ConversationID) == nil {
		return true
	}
	return false
}

// findPaneOwner returns another live agy session currently owning the same
// tmux pane (or same live agy PID).
func findPaneOwner(tmux *record.Tmux, agyPID int, excludeSession string) *State {
	entries, err := os.ReadDir(StateDir())
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		sid := strings.TrimSuffix(e.Name(), ".json")
		if sid == excludeSession {
			continue
		}
		st := LoadState(filepath.Join(StateDir(), e.Name()))
		if st.Record.Session == "" {
			continue
		}
		samePane := tmux != nil && st.Record.Tmux != nil &&
			st.Record.Tmux.Socket == tmux.Socket && st.Record.Tmux.Pane == tmux.Pane
		samePID := agyPID > 1 && st.AgyPID == agyPID
		if (samePane || samePID) && (st.AgyPID == 0 || pidAlive(st.AgyPID)) {
			return &st
		}
	}
	return nil
}

// retireSession stops an old session's heartbeat and removes its comb/state entries.
func retireSession(st *State) {
	if st == nil || st.Record.Session == "" {
		return
	}
	if st.HeartbeatPID > 1 && pidAlive(st.HeartbeatPID) {
		_ = syscall.Kill(st.HeartbeatPID, syscall.SIGTERM)
	}
	deleteRecord(st.Record.Session)
	_ = os.Remove(StatePath(st.Record.Session))
}

// ApplyDialogCheck inspects captured tmux pane text and sets/clears a "dialog" blocker on st
// when an interactive permission/question/auth prompt is detected in a working or background pane.
func ApplyDialogCheck(st *State, captured string, nowMs int64) (bell string, toast *string) {
	r := &st.Record
	prevState := r.State
	if r.Blocked == nil {
		r.Blocked = map[string]record.Cause{}
	}
	if reason, ok := tmux.DetectDialog(captured); ok {
		if _, exists := r.Blocked["dialog"]; !exists {
			r.Blocked["dialog"] = record.Cause{Reason: reason, At: nowMs}
		}
		r.State = "blocked"
	} else if _, had := r.Blocked["dialog"]; had {
		delete(r.Blocked, "dialog")
		if len(r.Blocked) == 0 && r.State == "blocked" {
			if r.Main {
				r.State = "working"
			} else if len(r.Subagents) > 0 || len(r.Background) > 0 {
				r.State = "background"
			} else {
				r.State = "awaiting"
			}
		}
	} else {
		return "", nil
	}
	if r.State != prevState {
		r.Since = nowMs
		r.Seq++
	}
	bell = deriveBell(prevState, r.State, st.Belled)
	if bell != "" {
		r.Rang = record.Rang{At: nowMs, Critical: bell == "critical"}
	}
	toast = deriveToast(st, r)
	return bell, toast
}

// RunHeartbeat runs `pulse agy-heartbeat <session> <agyPid>`: renews the
// session's comb record every 5s (merging agy_statusline.<id> telemetry) until
// the owning agy process exits.
func RunHeartbeat(session string, agyPID int) {
	path := StatePath(session)
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	var judgeRunning atomic.Bool

	for range ticker.C {
		if agyPID > 0 && !pidAlive(agyPID) {
			deleteRecord(session)
			_ = os.Remove(path)
			return
		}
		st := LoadState(path)
		if st.Record.Session == "" {
			return
		}
		nowMs := time.Now().UnixMilli()
		var lastResponse string
		if mtime := statMtimeMs(st.TranscriptPath); mtime > 0 && mtime != st.LastTranscriptMtime {
			sum := readTranscript(st.TranscriptPath)
			st.LastTranscriptMtime = mtime
			st.Record.CacheAlert = detectCacheAlert(sum.Turns)
			lastResponse = sum.LastResponse
		}
		snap := fetchStatusline(session)
		bell, toast := MergeStatusline(&st, snap, nowMs)
		if st.Record.Tmux != nil && (st.Record.State == "working" || st.Record.State == "background" || st.Record.Blocked["dialog"].At > 0) {
			if captured, err := tmux.CapturePane(st.Record.Tmux.Socket, st.Record.Tmux.Pane, 15); err == nil {
				dBell, dToast := ApplyDialogCheck(&st, captured, nowMs)
				if dBell != "" {
					bell = dBell
				}
				if dToast != nil {
					toast = dToast
				}
			}
		}
		pending := st.JudgePending
		if pending > 0 && st.Record.State == "awaiting" && st.Record.Since == pending && st.TranscriptPath != "" && judgeRunning.CompareAndSwap(false, true) {
			answer := lastResponse
			tPath := st.TranscriptPath
			stCopy := st
			go func() {
				defer judgeRunning.Store(false)
				if answer == "" {
					answer = readTranscript(tPath).LastResponse
				}
				p, ok := askJudge(context.Background(), answer)
				var jp *float64
				if ok {
					jp = &p
				}
				recordDatasetExample(&stCopy, answer, "turn_end", jp, time.Now())
				cur := LoadState(path)
				if cur.Record.Session == "" || cur.Record.State != "awaiting" || cur.Record.Since != pending {
					return
				}
				cur.JudgePending = 0
				if ok {
					cur.Record.MayNeed = p
				}
				cur.Record.Seq++
				_ = SaveState(path, cur)
				publishRecord(cur.Record)
			}()
		}
		_ = SaveState(path, st)
		publishRecord(st.Record)
		notify(st.Record.Tmux, bell, toast)
	}
}

func deriveBell(prev, cur string, belled bool) string {
	if cur == prev {
		return ""
	}
	if cur == "blocked" || cur == "failed" || cur == "person" {
		return "critical"
	}
	if cur == "awaiting" && !belled && (prev == "working" || prev == "background") {
		return "normal"
	}
	return ""
}

func deriveToast(st *State, r *record.Record) *string {
	var want string
	switch r.State {
	case "blocked":
		for _, c := range r.Blocked {
			want = c.Reason
			break
		}
	case "person":
		want = r.Waits
		if want == "" {
			want = "waiting for your answer"
		}
	}
	if want == st.Toast {
		return nil
	}
	st.Toast = want
	return &want
}

// isAbnormalTermination reports whether a Stop hook's TerminationReason indicates the turn did
// not finish cleanly (e.g. step limit, timeout, cancellation) and warrants an amber check.
func isAbnormalTermination(reason string) bool {
	r := strings.ToUpper(strings.TrimSpace(reason))
	switch r {
	case "", "NO_TOOL_CALL", "COMPLETED", "STOP", "END_TURN", "NORMAL", "SUCCESS":
		return false
	default:
		return true
	}
}

func askQuestionSummary(tc *ToolCall) string {
	if tc != nil && tc.Args != nil {
		if qs, ok := tc.Args["questions"].([]any); ok && len(qs) > 0 {
			if q0, ok := qs[0].(map[string]any); ok {
				if text, ok := q0["question"].(string); ok && strings.TrimSpace(text) != "" {
					return collapsePrompt(text, 80)
				}
			}
		}
	}
	return "your answer"
}

func collapsePrompt(s string, maxLen int) string {
	fields := strings.Fields(s)
	out := strings.Join(fields, " ")
	runes := []rune(out)
	if len(runes) > maxLen {
		return string(runes[:maxLen])
	}
	return out
}

func toolCommand(tc *ToolCall) string {
	if tc == nil || tc.Args == nil {
		return ""
	}
	for _, k := range []string{"CommandLine", "command", "Path", "TargetFile", "query"} {
		if v, ok := tc.Args[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func toolDescription(tc *ToolCall) string {
	if tc == nil || tc.Args == nil {
		return ""
	}
	if v, ok := tc.Args["toolSummary"].(string); ok {
		return v
	}
	return ""
}

func paneInfo() *record.Tmux {
	pane := os.Getenv("TMUX_PANE")
	tmux := os.Getenv("TMUX")
	if pane == "" || tmux == "" {
		return nil
	}
	return &record.Tmux{Socket: record.Socket(tmux), Pane: pane}
}

func gitBranch(cwd string) string {
	if cwd == "" {
		return ""
	}
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func publishRecord(r record.Record) {
	b, err := json.Marshal(r)
	if err != nil {
		return
	}
	cmd := exec.Command("comb", "put", "--global", "--ttl", recordTTL, "pulse.sessions."+r.Session, "-")
	cmd.Stdin = bytes.NewReader(b)
	_ = cmd.Run()
}

func deleteRecord(session string) {
	cmd := exec.Command("comb", "put", "--global", "pulse.sessions."+session, "null")
	_ = cmd.Run()
}

func fetchStatusline(session string) *StatuslineSnapshot {
	cmd := exec.Command("comb", "get", "--global", "-f", "json", "agy_statusline."+session)
	out, err := cmd.Output()
	trimmed := bytes.TrimSpace(out)
	if err != nil || len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var snap StatuslineSnapshot
	if json.Unmarshal(trimmed, &snap) != nil {
		return nil
	}
	return &snap
}

func notify(tmux *record.Tmux, bell string, toast *string) {
	if tmux == nil {
		return
	}
	if bell == "critical" || (bell == "normal" && !isParked(tmux) && !isFocused(tmux)) {
		ringBell(tmux)
	}
	if toast != nil {
		writeToast(tmux.Pane, *toast)
	}
}

func isFocused(t *record.Tmux) bool {
	out, err := exec.Command("tmux", "-S", t.Socket, "display-message", "-p", "-t", t.Pane, "#{pane_active}|#{window_active}").Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "1|1"
}

func isParked(t *record.Tmux) bool {
	out, err := exec.Command("tmux", "-S", t.Socket, "display-message", "-p", "-t", t.Pane, "#{@pulse_idle}|#{@precollapse_h}").Output()
	if err != nil {
		return false
	}
	parts := strings.Split(strings.TrimSpace(string(out)), "|")
	return (len(parts) > 0 && parts[0] == "1") || (len(parts) > 1 && parts[1] != "")
}

func ringBell(t *record.Tmux) {
	out, err := exec.Command("tmux", "-S", t.Socket, "display-message", "-p", "-t", t.Pane, "#{pane_tty}").Output()
	if err != nil {
		return
	}
	tty := strings.TrimSpace(string(out))
	if tty == "" {
		return
	}
	if f, err := os.OpenFile(tty, os.O_WRONLY, 0); err == nil {
		_, _ = f.WriteString("\x07")
		_ = f.Close()
	}
}

func writeToast(pane, reason string) {
	dir := strings.TrimSpace(os.Getenv("PULSE_TOAST_DIR"))
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	id := strings.TrimPrefix(pane, "%")
	var lines []string
	if reason == "" {
		lines = []string{"", "--remove", "--group", "pulse-" + id}
	} else {
		if len(reason) > 300 {
			reason = reason[:300]
		}
		lines = []string{"", "--title", "Antigravity needs you", "--message", reason, "--sound", "Glass", "--ignore-dnd", "--group", "pulse-" + id}
	}
	file := filepath.Join(dir, fmt.Sprintf("pulse-%s-%d.req", id, time.Now().UnixMilli()))
	_ = os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func pidAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// findAgyPID walks up parent PIDs looking for the `agy` process so the
// heartbeat exits as soon as `agy` terminates (even on SIGKILL).
func findAgyPID() int {
	pid := os.Getppid()
	for i := 0; i < 6 && pid > 1; i++ {
		out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			break
		}
		fields := strings.Fields(strings.TrimSpace(string(out)))
		if len(fields) < 2 {
			break
		}
		comm := filepath.Base(fields[1])
		if strings.Contains(strings.ToLower(comm), "agy") || strings.Contains(strings.ToLower(comm), "antigravity") {
			return pid
		}
		ppid, err := strconv.Atoi(fields[0])
		if err != nil || ppid == pid {
			break
		}
		pid = ppid
	}
	return os.Getppid()
}

func spawnHeartbeat(session string, agyPID int) int {
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	cmd := exec.Command(exe, "agy-heartbeat", session, strconv.Itoa(agyPID))
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid
}

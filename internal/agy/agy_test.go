package agy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pulse/internal/record"
)

func TestApplyEventLifecycle(t *testing.T) {
	var st State
	tm := &record.Tmux{Socket: "/tmp/tmux-1000/default", Pane: "%42"}

	// 1. SessionStart
	bell, toast := ApplyEvent(&st, HookInput{
		ConversationID: "conv-1",
		HookEventName:  "SessionStart",
		Cwd:            "/tmp/repo",
		ModelName:      "Gemini 4 Neon (Medium)",
	}, tm, "main", 1000)
	if st.Record.Host != "agy" || st.Record.State != "awaiting" || bell != "" || toast != nil {
		t.Fatalf("SessionStart unexpected: host=%q state=%q bell=%q toast=%v", st.Record.Host, st.Record.State, bell, toast)
	}

	// 2. PreInvocation
	bell, _ = ApplyEvent(&st, HookInput{
		ConversationID: "conv-1",
		HookEventName:  "PreInvocation",
		LastUserInput:  "  add agy   support to pulse  ",
	}, tm, "main", 2000)
	if st.Record.State != "working" || !st.Record.Main || st.Record.Title != "add agy support to pulse" || bell != "" {
		t.Fatalf("PreInvocation unexpected: %+v bell=%q", st.Record, bell)
	}

	// 3. PreToolUse
	ApplyEvent(&st, HookInput{
		ConversationID: "conv-1",
		HookEventName:  "PreToolUse",
		ToolCall: &ToolCall{
			ID:   "tc-1",
			Name: "run_command",
			Args: map[string]any{"CommandLine": "go test ./...", "toolSummary": "Run tests"},
		},
	}, tm, "main", 3000)
	fg, ok := st.Record.Fg["tc-1"]
	if !ok || fg.Tool != "run_command" || fg.Command != "go test ./..." || fg.Description != "Run tests" {
		t.Fatalf("PreToolUse fg unexpected: %+v", st.Record.Fg)
	}

	// 4. PostToolUse
	ApplyEvent(&st, HookInput{
		ConversationID: "conv-1",
		HookEventName:  "PostToolUse",
		ToolCall:       &ToolCall{ID: "tc-1", Name: "run_command"},
	}, tm, "main", 4000)
	if len(st.Record.Fg) != 0 {
		t.Fatalf("PostToolUse did not clear fg: %+v", st.Record.Fg)
	}

	// 5. Stop (fullyIdle = true -> awaiting + normal bell)
	idle := true
	bell, _ = ApplyEvent(&st, HookInput{
		ConversationID:    "conv-1",
		HookEventName:     "Stop",
		TerminationReason: "NO_TOOL_CALL",
		FullyIdle:         &idle,
	}, tm, "main", 5000)
	if st.Record.State != "awaiting" || st.Record.Main || bell != "normal" {
		t.Fatalf("Stop unexpected: state=%q main=%v bell=%q", st.Record.State, st.Record.Main, bell)
	}

	// 6. Stop with ERROR -> failed + critical bell
	bell, _ = ApplyEvent(&st, HookInput{
		ConversationID:    "conv-1",
		HookEventName:     "Stop",
		TerminationReason: "ERROR",
		Error:             "quota exceeded",
	}, tm, "main", 6000)
	if st.Record.State != "failed" || st.Record.Failed != "quota exceeded" || bell != "critical" {
		t.Fatalf("Error stop unexpected: state=%q failed=%q bell=%q", st.Record.State, st.Record.Failed, bell)
	}
}

func TestMergeStatuslineBlockedAndTelemetry(t *testing.T) {
	st := State{
		Record: record.Record{
			Session: "conv-2",
			Host:    "agy",
			State:   "working",
			Since:   1000,
		},
	}

	raw := `{
		"conversation_title": "Pulse integration",
		"agent_state": "tool_use",
		"tool_confirmation_pending": true,
		"task_count": 2,
		"model": { "id": "Gemini 4 Neon (Medium)", "display_name": "Gemini 4 Neon (Medium)" },
		"context_window": { "context_window_size": 1000000, "used_percentage": 25.0, "total_input_tokens": 250000 },
		"cost": { "total_usd": 0.42 },
		"subagents": [
			{ "name": "research", "role": "Codebase Researcher", "status": "running" },
			{ "name": "old", "role": "Done", "status": "completed" }
		]
	}`
	var snap StatuslineSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatal(err)
	}

	bell, toast := MergeStatusline(&st, &snap, 2000)
	if st.Record.State != "blocked" || bell != "critical" || toast == nil || *toast != "tool confirmation" {
		t.Fatalf("expected blocked+critical+toast, got state=%q bell=%q toast=%v", st.Record.State, bell, toast)
	}
	if st.Record.Title != "Pulse integration" || st.Record.Cost != 0.42 || st.Record.Context.Tokens != 250000 {
		t.Fatalf("telemetry not merged: %+v", st.Record)
	}
	if len(st.Record.Subagents) != 1 || len(st.Record.Background) != 2 {
		t.Fatalf("subagents/background mismatch: subs=%+v bg=%+v", st.Record.Subagents, st.Record.Background)
	}

	// Clearing confirmation + going idle with running subagent -> background + clear toast
	snap.ToolConfirmationPending = false
	snap.AgentState = "idle"
	bell, toast = MergeStatusline(&st, &snap, 3000)
	if st.Record.State != "background" || toast == nil || *toast != "" || bell != "" {
		t.Fatalf("expected background+clear toast, got state=%q bell=%q toast=%v", st.Record.State, bell, toast)
	}
}

func TestIsSubagentHook(t *testing.T) {
	workingOwner := &State{
		Record: record.Record{Session: "main-1", State: "working", Main: true},
	}
	// Any hook while main is working is a subagent.
	if !isSubagentHook(HookInput{ConversationID: "sub-1", HookEventName: "SessionStart", LastUserInput: "task"}, workingOwner) {
		t.Fatal("expected subagent when owner is working")
	}

	idleOwner := &State{
		Record: record.Record{Session: "main-1", State: "awaiting", Main: false},
	}
	// A user typing a prompt in a new conversation while owner is idle is a real switch.
	if isSubagentHook(HookInput{ConversationID: "new-1", HookEventName: "PreInvocation", LastUserInput: "hello"}, idleOwner) {
		t.Fatal("expected real conversation switch when owner is idle and user prompted")
	}
	// A silent SessionStart with no prompt and no statusline entry is ignored as a subagent.
	if !isSubagentHook(HookInput{ConversationID: "sub-2", HookEventName: "SessionStart"}, idleOwner) {
		t.Fatal("expected subagent for silent hook without prompt or statusline")
	}
}

func TestAskQuestionAndAbnormalTermination(t *testing.T) {
	var st State
	tm := &record.Tmux{Socket: "/tmp/tmux-1000/default", Pane: "%42"}

	ApplyEvent(&st, HookInput{
		ConversationID: "conv-q",
		HookEventName:  "PreInvocation",
		TranscriptPath: "/tmp/transcript.jsonl",
		LastUserInput:  "deploy it",
	}, tm, "main", 1000)

	// PreToolUse ask_question -> state "person", critical bell + toast
	bell, toast := ApplyEvent(&st, HookInput{
		ConversationID: "conv-q",
		HookEventName:  "PreToolUse",
		ToolCall: &ToolCall{
			ID:   "q-1",
			Name: "ask_question",
			Args: map[string]any{
				"questions": []any{
					map[string]any{"question": "Deploy to staging or prod?"},
				},
			},
		},
	}, tm, "main", 2000)
	if st.Record.State != "person" || st.Record.Waits != "Deploy to staging or prod?" || bell != "critical" || toast == nil || *toast != "Deploy to staging or prod?" {
		t.Fatalf("ask_question unexpected: state=%q waits=%q bell=%q toast=%v", st.Record.State, st.Record.Waits, bell, toast)
	}

	// PostToolUse ask_question -> clears Waits and resumes working
	_, toast = ApplyEvent(&st, HookInput{
		ConversationID: "conv-q",
		HookEventName:  "PostToolUse",
		ToolCall:       &ToolCall{ID: "q-1", Name: "ask_question"},
	}, tm, "main", 3000)
	if st.Record.State != "working" || st.Record.Waits != "" || toast == nil || *toast != "" {
		t.Fatalf("post ask_question unexpected: state=%q waits=%q toast=%v", st.Record.State, st.Record.Waits, toast)
	}

	// Abnormal termination -> unsure
	idle := true
	ApplyEvent(&st, HookInput{
		ConversationID:    "conv-q",
		HookEventName:     "Stop",
		TerminationReason: "MAX_STEPS",
		FullyIdle:         &idle,
	}, tm, "main", 4000)
	if st.Record.State != "unsure" || st.JudgePending != 0 {
		t.Fatalf("abnormal stop unexpected: state=%q judgePending=%d", st.Record.State, st.JudgePending)
	}

	// Normal stop with transcript sets JudgePending
	ApplyEvent(&st, HookInput{
		ConversationID: "conv-q",
		HookEventName:  "PreInvocation",
		LastUserInput:  "continue",
	}, tm, "main", 5000)
	ApplyEvent(&st, HookInput{
		ConversationID:    "conv-q",
		HookEventName:     "Stop",
		TerminationReason: "NO_TOOL_CALL",
		FullyIdle:         &idle,
	}, tm, "main", 6000)
	if st.Record.State != "awaiting" || st.JudgePending != 6000 {
		t.Fatalf("normal stop should queue judge: state=%q judgePending=%d", st.Record.State, st.JudgePending)
	}
}

func TestMergeStatuslinePreservesMovedAtUntilProgress(t *testing.T) {
	st := State{
		Record: record.Record{Session: "conv-bg", Host: "agy", State: "background", Since: 1000},
	}
	snap := &StatuslineSnapshot{
		AgentState: "idle",
		TaskCount:  1,
		Subagents: []struct {
			Name   string `json:"name"`
			Role   string `json:"role"`
			Status string `json:"status"`
		}{{Name: "r1", Role: "Researcher", Status: "running"}},
	}

	MergeStatusline(&st, snap, 10_000)
	if st.Record.Subagents["r1"].StartedAt != 10_000 || st.Record.Subagents["r1"].MovedAt != 10_000 {
		t.Fatalf("initial subagent timestamps: %+v", st.Record.Subagents["r1"])
	}
	if st.Record.Background[0].FirstSeen != 10_000 || st.Record.Background[0].MovedAt != 10_000 {
		t.Fatalf("initial bg timestamps: %+v", st.Record.Background[0])
	}

	// Heartbeat with no progress keeps StartedAt/FirstSeen/MovedAt frozen.
	MergeStatusline(&st, snap, 25_000)
	if st.Record.Subagents["r1"].MovedAt != 10_000 || st.Record.Background[0].MovedAt != 10_000 {
		t.Fatalf("MovedAt should not advance without progress: sub=%+v bg=%+v", st.Record.Subagents["r1"], st.Record.Background[0])
	}

	// Transcript mtime advancing bumps MovedAt while preserving StartedAt/FirstSeen.
	st.LastTranscriptMtime = 30_000
	MergeStatusline(&st, snap, 35_000)
	if st.Record.Subagents["r1"].StartedAt != 10_000 || st.Record.Subagents["r1"].MovedAt != 35_000 {
		t.Fatalf("subagent progress unexpected: %+v", st.Record.Subagents["r1"])
	}
	if st.Record.Background[0].FirstSeen != 10_000 || st.Record.Background[0].MovedAt != 35_000 {
		t.Fatalf("bg progress unexpected: %+v", st.Record.Background[0])
	}
}

func TestDetectCacheAlert(t *testing.T) {
	base := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

	// Healthy high-hit turns -> nil
	healthy := []plannerTurn{
		{At: base, InputTokens: 5_000, CacheReadTokens: 45_000},
		{At: base.Add(30 * time.Second), InputTokens: 4_000, CacheReadTokens: 50_000},
		{At: base.Add(60 * time.Second), InputTokens: 3_000, CacheReadTokens: 55_000},
	}
	if a := detectCacheAlert(healthy); a != nil {
		t.Fatalf("expected nil for healthy turns, got %+v", a)
	}

	// 3 rapid turns <50% hit on >=20k context -> thrash
	thrash := []plannerTurn{
		{At: base, InputTokens: 20_000, CacheReadTokens: 5_000},
		{At: base.Add(30 * time.Second), InputTokens: 22_000, CacheReadTokens: 4_000},
		{At: base.Add(60 * time.Second), InputTokens: 25_000, CacheReadTokens: 3_000},
	}
	if a := detectCacheAlert(thrash); a == nil || a.Kind != "thrash" {
		t.Fatalf("expected thrash alert, got %+v", a)
	}

	// 3 turns with >2m gaps -> not thrash
	sparse := []plannerTurn{
		{At: base, InputTokens: 20_000, CacheReadTokens: 5_000},
		{At: base.Add(10 * time.Minute), InputTokens: 22_000, CacheReadTokens: 4_000},
		{At: base.Add(20 * time.Minute), InputTokens: 25_000, CacheReadTokens: 3_000},
	}
	if a := detectCacheAlert(sparse); a != nil {
		t.Fatalf("sparse small turns should not alert, got %+v", a)
	}

	// Repeated cold re-prefills on >=100k context -> reheat
	reheat := []plannerTurn{
		{At: base, InputTokens: 120_000, CacheReadTokens: 0},
		{At: base.Add(15 * time.Minute), InputTokens: 125_000, CacheReadTokens: 2_000},
		{At: base.Add(30 * time.Minute), InputTokens: 130_000, CacheReadTokens: 1_000},
	}
	if a := detectCacheAlert(reheat); a == nil || a.Kind != "reheat" {
		t.Fatalf("expected reheat alert, got %+v", a)
	}
}

func TestReadTranscriptAndJudge(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "transcript.jsonl")
	lines := strings.Join([]string{
		`{"type":"USER_INPUT","content":"hello"}`,
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-06T01:00:00Z","input_tokens":20000,"cache_read_tokens":2000,"content":"Working on it."}`,
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-06T01:00:30Z","input_tokens":22000,"cache_read_tokens":2000,"content":"Should I merge this PR?"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tp, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := readTranscript(tp)
	if sum.LastResponse != "Should I merge this PR?" || len(sum.Turns) != 2 {
		t.Fatalf("readTranscript unexpected: %+v", sum)
	}

	if masked := maskForJudge("token=abc123 https://example.com user@test.com"); strings.Contains(masked, "abc123") || strings.Contains(masked, "example.com") || strings.Contains(masked, "user@test.com") {
		t.Fatalf("maskForJudge leaked secret: %q", masked)
	}

	var gotAuth, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotModel = req.Model
		_, _ = w.Write([]byte(`{"answers":{"needs":{"noul":0.42}}}`))
	}))
	defer srv.Close()
	t.Setenv("PULSE_JUDGE_URL", srv.URL)
	t.Setenv("PULSE_JUDGE_MODEL", "kev-latest")
	t.Setenv("PULSE_JUDGE_API_KEY", "sk-test-123")
	t.Setenv("PULSE_JUDGE_THRESHOLD", "0.35")
	t.Setenv("PULSE_JUDGE_TIMEOUT", "10")
	p, ok := askJudge(context.Background(), sum.LastResponse)
	if !ok || p != 0.42 || gotAuth != "Bearer sk-test-123" || gotModel != "kev-latest" {
		t.Fatalf("askJudge unexpected: p=%v ok=%v auth=%q model=%q", p, ok, gotAuth, gotModel)
	}
	// Above-score threshold suppresses match
	t.Setenv("PULSE_JUDGE_THRESHOLD", "0.5")
	if _, ok := askJudge(context.Background(), sum.LastResponse); ok {
		t.Fatal("expected p=0.42 to be rejected at threshold 0.5")
	}
}

func TestDatasetCollectionAndDialogCheck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATASET_DIR", dir)

	st := State{
		Record: record.Record{
			Session: "conv-ds",
			Host:    "agy",
			State:   "awaiting",
		},
	}
	jp := 0.77
	now := time.Date(2026, 12, 8, 1, 30, 0, 0, time.UTC)
	recordDatasetExample(&st, "Deployed to 10.0.0.8 with token=secret123. Ready to merge?", "turn_end", &jp, now)

	raw, err := os.ReadFile(filepath.Join(dir, "2026-12-08.jsonl"))
	if err != nil {
		t.Fatalf("dataset file missing: %v", err)
	}
	line := string(raw)
	if strings.Contains(line, "secret123") || strings.Contains(line, "10.0.0.8") {
		t.Fatalf("dataset leaked unmasked secret/ip: %s", line)
	}
	if !strings.Contains(line, `"waiting_on"`) || !strings.Contains(line, `"judge_p":0.77`) {
		t.Fatalf("dataset missing expected Kev schema fields: %s", line)
	}

	// Dialog detection flips working -> blocked (critical bell) and clears back to working.
	st.Record.State = "working"
	st.Record.Main = true
	bell, toast := ApplyDialogCheck(&st, "Run git push?\nAllow once\nAlways allow\nEsc to cancel", 5000)
	if st.Record.State != "blocked" || bell != "critical" || toast == nil || *toast != "permission dialog" {
		t.Fatalf("dialog check did not block: state=%q bell=%q toast=%v", st.Record.State, bell, toast)
	}
	_, toast = ApplyDialogCheck(&st, "Compiling...\nDone.", 6000)
	if st.Record.State != "working" || toast == nil || *toast != "" {
		t.Fatalf("dialog check did not clear: state=%q toast=%v", st.Record.State, toast)
	}
}

package agy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// datasetRecord is a Kev-native (/v1/systemone + label) JSONL record written when PULSE_DATASET_DIR
// is configured. All text is scrubbed through maskForJudge before touching disk.
type datasetRecord struct {
	State     map[string]any `json:"state"`
	Questions map[string]any `json:"questions"`
	Meta      datasetMeta    `json:"meta"`
}

type datasetMeta struct {
	At     int64    `json:"at"`
	Host   string   `json:"host"`
	Sess   string   `json:"session"`
	Signal string   `json:"signal"`
	JudgeP *float64 `json:"judge_p,omitempty"`
}

var waitingOnQuestion = map[string]any{
	"type":         "choice",
	"instructions": "Who is this coding agent session waiting on now?",
	"criteria": map[string]string{
		"person":   "It asks the user a question, offers options to pick, or waits on their approval, decision, test, sign-in, or action.",
		"own_work": "It is waiting on its own background commands, builds, polls, or subagents to finish.",
		"peer":     "It is waiting on another agent or peer session to reply.",
		"done":     "It finished reporting what was done or found, with nothing asked of the user and nothing pending.",
		"unclear":  "It stopped mid-task, hit a limit, or left the next step ambiguous.",
	},
}

func datasetDir() string {
	return strings.TrimSpace(os.Getenv("PULSE_DATASET_DIR"))
}

// recordDatasetExample appends one masked, Kev-native JSONL example to
// $PULSE_DATASET_DIR/YYYY-MM-DD.jsonl when PULSE_DATASET_DIR is set.
func recordDatasetExample(st *State, answer, signal string, judgeP *float64, now time.Time) {
	dir := datasetDir()
	if dir == "" || strings.TrimSpace(answer) == "" {
		return
	}
	r := st.Record
	rec := datasetRecord{
		State: map[string]any{
			"message":    maskForJudge(answer),
			"host":       "agy",
			"state":      r.State,
			"subagents":  len(r.Subagents),
			"background": len(r.Background),
		},
		Questions: map[string]any{
			"waiting_on": waitingOnQuestion,
			"needs": map[string]any{
				"type":         "noul",
				"instructions": "Does `message` say that the work is waiting on the reader: asking them to act, decide, approve, test, sign in or answer before it can continue?",
				"criteria": map[string]string{
					"true":  "It asks the reader something, offers options for them to pick, says something waits on their go, decision, command or check, or hands them a step to do.",
					"false": "It only reports what was done or found, or says what the writer will do next by itself, with nothing asked of the reader.",
				},
			},
		},
		Meta: datasetMeta{
			At:     now.UnixMilli(),
			Host:   "agy",
			Sess:   r.Session,
			Signal: signal,
			JudgeP: judgeP,
		},
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dir, now.UTC().Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

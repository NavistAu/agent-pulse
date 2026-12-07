package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultJudgeModel = "clef-flash"
	judgeTimeout      = 45 * time.Second
	mayNeedMin        = 0.5
	judgeMaxChars     = 2000
)

var judgeMasks = []struct {
	rx  *regexp.Regexp
	sub string
}{
	{regexp.MustCompile(`(?i)(token|key|password|secret|bearer)\s*[=:]\s*\S+`), `$1=…`},
	{regexp.MustCompile(`\b(https?|op|bao|vault)://\S+`), `<url>`},
	{regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}(/\d+)?\b`), `<ip>`},
	{regexp.MustCompile(`(?i)\b[\w-]+(\.[\w-]+)*\.(internal|lan|local|home\.arpa)\b`), `<host>`},
	{regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.]+`), `<email>`},
	{regexp.MustCompile(`\b\+?\d{2,4}[\s-]?\d{3,4}[\s-]?\d{3,4}\b`), `<phone>`},
	{regexp.MustCompile(`(?i)(\$|\bAUD\s?|\bUSD\s?|\bEUR\s?)\s?\d[\d,]*(\.\d+)?k?\b`), `<amount>`},
}

// maskForJudge scrubs secrets and identifying details before sending a turn-end message to the
// LAN judge model, keeping the head and tail when longer than judgeMaxChars.
func maskForJudge(text string) string {
	t := strings.TrimSpace(text)
	for _, m := range judgeMasks {
		t = m.rx.ReplaceAllString(t, m.sub)
	}
	runes := []rune(t)
	if len(runes) <= judgeMaxChars {
		return t
	}
	return string(runes[:600]) + "\n…\n" + string(runes[len(runes)-1400:])
}

type judgeRequest struct {
	Model     string         `json:"model"`
	State     map[string]any `json:"state"`
	Questions map[string]any `json:"questions"`
}

func judgeBody(answer string) ([]byte, error) {
	model := strings.TrimSpace(os.Getenv("PULSE_JUDGE_MODEL"))
	if model == "" {
		model = defaultJudgeModel
	}
	req := judgeRequest{
		Model: model,
		State: map[string]any{"message": maskForJudge(answer)},
		Questions: map[string]any{
			"needs": map[string]any{
				"type":         "noul",
				"instructions": "Does `message` say that the work is waiting on the reader: asking them to act, decide, approve, test, sign in or answer before it can continue?",
				"criteria": map[string]string{
					"true":  "It asks the reader something, offers options for them to pick, says something waits on their go, decision, command or check, or hands them a step to do.",
					"false": "It only reports what was done or found, or says what the writer will do next by itself, with nothing asked of the reader.",
				},
			},
		},
	}
	return json.Marshal(req)
}

func parseJudged(raw []byte) (float64, bool) {
	var resp struct {
		Answers struct {
			Needs struct {
				Noul *float64 `json:"noul"`
			} `json:"needs"`
		} `json:"answers"`
	}
	if json.Unmarshal(raw, &resp) != nil || resp.Answers.Needs.Noul == nil {
		return 0, false
	}
	p := *resp.Answers.Needs.Noul
	if p < 0 || p > 1 {
		return 0, false
	}
	return p, true
}

// judgeURL returns the configured turn-end judge endpoint, or "" when unconfigured/disabled.
func judgeURL() string {
	if strings.TrimSpace(os.Getenv("PULSE_JUDGE")) == "0" {
		return ""
	}
	v := strings.TrimSpace(os.Getenv("PULSE_JUDGE_URL"))
	if v == "" || strings.EqualFold(v, "off") || v == "0" {
		return ""
	}
	return v
}

func judgeThreshold() float64 {
	if s := strings.TrimSpace(os.Getenv("PULSE_JUDGE_THRESHOLD")); s != "" {
		if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 && v <= 1 {
			return v
		}
	}
	return mayNeedMin
}

func judgeTimeoutDuration() time.Duration {
	if s := strings.TrimSpace(os.Getenv("PULSE_JUDGE_TIMEOUT")); s != "" {
		if secs, err := strconv.ParseFloat(s, 64); err == nil && secs > 0 {
			return time.Duration(secs * float64(time.Second))
		}
	}
	return judgeTimeout
}

// askJudge asks the configured System One judge endpoint whether the agent's last message leaves
// the work waiting on the person. Returns (p, true) when p >= threshold, else (0, false).
func askJudge(ctx context.Context, answer string) (float64, bool) {
	url := judgeURL()
	if url == "" || strings.TrimSpace(answer) == "" {
		return 0, false
	}
	body, err := judgeBody(answer)
	if err != nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTimeoutDuration())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, false
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(os.Getenv("PULSE_JUDGE_API_KEY")); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return 0, false
	}
	p, ok := parseJudged(raw)
	if !ok || p < judgeThreshold() {
		return 0, false
	}
	return p, true
}

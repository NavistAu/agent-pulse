package agy

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"pulse/internal/record"
)

type plannerTurn struct {
	At              time.Time
	InputTokens     int
	CacheReadTokens int
}

type transcriptSummary struct {
	LastResponse string
	Turns        []plannerTurn
	ModTimeMs    int64
}

type transcriptLine struct {
	Type            string `json:"type"`
	CreatedAt       string `json:"created_at"`
	Content         string `json:"content"`
	InputTokens     int    `json:"input_tokens"`
	CacheReadTokens int    `json:"cache_read_tokens"`
}

const (
	thrashMinTurns   = 3
	thrashMaxGap     = 2 * time.Minute
	thrashMinContext = 20_000
	thrashHitPct     = 50.0

	reheatWindow     = 6
	reheatMinCold    = 2
	reheatMinContext = 100_000
	reheatHitPct     = 15.0
)

func statMtimeMs(path string) int64 {
	if path == "" {
		return 0
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixMilli()
}

// readTranscript scans an agy transcript.jsonl for PLANNER_RESPONSE turns and the last assistant text.
func readTranscript(path string) transcriptSummary {
	var out transcriptSummary
	if path == "" {
		return out
	}
	fi, err := os.Stat(path)
	if err != nil {
		return out
	}
	out.ModTimeMs = fi.ModTime().UnixMilli()
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var tl transcriptLine
		if json.Unmarshal(line, &tl) != nil || tl.Type != "PLANNER_RESPONSE" {
			continue
		}
		if strings.TrimSpace(tl.Content) != "" {
			out.LastResponse = tl.Content
		}
		if tl.InputTokens > 0 || tl.CacheReadTokens > 0 {
			at, _ := time.Parse(time.RFC3339, tl.CreatedAt)
			out.Turns = append(out.Turns, plannerTurn{
				At:              at,
				InputTokens:     tl.InputTokens,
				CacheReadTokens: tl.CacheReadTokens,
			})
		}
	}
	return out
}

// detectCacheAlert inspects recent agy planner turns and returns an actionable finding only when
// there is a clear anomaly (prefix thrashing or repeated cold re-prefills on a large context).
func detectCacheAlert(turns []plannerTurn) *record.CacheAlert {
	if len(turns) == 0 {
		return nil
	}

	// 1. Prefix thrashing: >=3 consecutive rapid turns (<2m apart) on >=20k context with <50% hit.
	if len(turns) >= thrashMinTurns {
		recent := turns[len(turns)-thrashMinTurns:]
		thrashing := true
		for i, t := range recent {
			total := t.InputTokens + t.CacheReadTokens
			if total < thrashMinContext {
				thrashing = false
				break
			}
			hitPct := float64(t.CacheReadTokens) / float64(total) * 100
			if hitPct >= thrashHitPct {
				thrashing = false
				break
			}
			if i > 0 && !t.At.IsZero() && !recent[i-1].At.IsZero() && t.At.Sub(recent[i-1].At) > thrashMaxGap {
				thrashing = false
				break
			}
		}
		if thrashing {
			return &record.CacheAlert{
				Kind:   "thrash",
				Detail: fmt.Sprintf("prefix thrashing (%d rapid turns <50%% hit)", thrashMinTurns),
			}
		}
	}

	// 2. Repeated cold re-prefills on a large context: >=2 cold (<15% hit) turns on >=100k ctx
	// within the last 6 turns (excluding turn 0 of a brand-new conversation).
	start := max(1, len(turns)-reheatWindow)
	coldCount, lastTotal := 0, 0
	for _, t := range turns[start:] {
		total := t.InputTokens + t.CacheReadTokens
		if total < reheatMinContext {
			continue
		}
		hitPct := float64(t.CacheReadTokens) / float64(total) * 100
		if hitPct < reheatHitPct {
			coldCount++
			lastTotal = total
		}
	}
	if coldCount >= reheatMinCold {
		return &record.CacheAlert{
			Kind:   "reheat",
			Detail: fmt.Sprintf("repeated cold re-prefills (%dk ctx) · consider /compact", lastTotal/1000),
		}
	}

	return nil
}

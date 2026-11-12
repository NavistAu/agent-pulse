// Package badge renders session records as the short glyph strings tmux shows.
package badge

import (
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"pulse/internal/record"
)

var (
	mainFrames  = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	fgFrames    = []rune("◐◓◑◒")
	agentFrames = []rune("⣾⣽⣻⢿⡿⣟⣯⣷")
	bgFrames    = []rune("·∙●∙")
)

// Frames depend on the clock alone: tmux redraws every second and keeps no state for us.
func frame(f []rune, now time.Time, period time.Duration) string {
	return string(f[(now.UnixMilli()/period.Milliseconds())%int64(len(f))])
}

// Spinner is a lane's frame at now, advancing every period ("main", "fg", "agent" or "bg").
func Spinner(lane string, now time.Time, period time.Duration) string {
	f := map[string][]rune{"main": mainFrames, "fg": fgFrames, "agent": agentFrames, "bg": bgFrames}[lane]
	return frame(f, now, period)
}

func counted(glyph string, n int) string {
	if n > 1 {
		return glyph + strconv.Itoa(n)
	}
	return glyph
}

func since(ms int64, now time.Time) time.Duration { return now.Sub(time.UnixMilli(ms)) }

// IdleFrom is when the session last asked the model for anything (its start if never).
func IdleFrom(r record.Record) int64 {
	if r.LastRequest > 0 {
		return r.LastRequest
	}
	return r.Since
}

func Minutes(d time.Duration) string { return strconv.Itoa(int(d/time.Minute)) + "m" }

// NextWake is the time until the soonest of the crons fires; false if none parses.
func NextWake(crons []record.Cron, now time.Time) (time.Duration, bool) {
	var best time.Duration
	found := false
	for _, c := range crons {
		s, err := cron.ParseStandard(c.Schedule)
		if err != nil {
			continue
		}
		if d := s.Next(now).Sub(now); !found || d < best {
			best, found = d, true
		}
	}
	return best, found
}

func Badge(r record.Record, now time.Time) string {
	switch r.State {
	case "awaiting":
		return "◆ " + Minutes(since(IdleFrom(r), now))
	case "sleeping":
		if d, ok := NextWake(r.Crons, now); ok {
			return "☾" + Minutes(d+time.Minute-time.Nanosecond) // rounded up: it counts down
		}
		return "☾"
	}
	var parts []string
	if r.State == "blocked" {
		parts = append(parts, "!")
	}
	if r.Main {
		parts = append(parts, frame(mainFrames, now, time.Second))
	}
	if n := len(r.Fg); n > 0 {
		parts = append(parts, counted(frame(fgFrames, now, time.Second), n))
	}
	if n := len(r.Agents); n > 0 {
		parts = append(parts, counted(frame(agentFrames, now, time.Second), n))
	}
	if n := len(r.Background); n > 0 {
		s := frame(bgFrames, now, 2*time.Second) + strconv.Itoa(n)
		if r.BackgroundUncertain {
			s += "?"
		}
		parts = append(parts, s)
	} else if r.State == "unsure" {
		parts = append(parts, "?")
	}
	if !r.Main && r.State != "blocked" && len(parts) > 0 {
		parts = append([]string{"·"}, parts...)
	}
	return strings.Join(parts, " ")
}

// Rollup is one window's badge: a single session's own, or counts per state, most urgent first.
func Rollup(recs []record.Record, now time.Time) string {
	switch len(recs) {
	case 0:
		return ""
	case 1:
		return Badge(recs[0], now)
	}
	n := map[string]int{}
	for _, r := range recs {
		n[r.State]++
	}
	var parts []string
	for _, s := range []struct {
		state, glyph string
		always       bool
	}{
		{"blocked", "!", true}, {"awaiting", "◆", true}, {"unsure", "?", false},
		{"working", frame(mainFrames, now, time.Second), false}, {"background", "∙", false}, {"sleeping", "☾", false},
	} {
		switch {
		case n[s.state] == 0:
		case s.always:
			parts = append(parts, s.glyph+strconv.Itoa(n[s.state]))
		default:
			parts = append(parts, counted(s.glyph, n[s.state]))
		}
	}
	return strings.Join(parts, " ")
}

// CacheLevel is how close the prompt cache is to expiring: ok, warn (from 80%) or over.
func CacheLevel(r record.Record, now time.Time) string {
	if r.LastRequest == 0 || r.CacheTTL == 0 {
		return "ok"
	}
	age := since(r.LastRequest, now).Milliseconds()
	switch {
	case age < r.CacheTTL*8/10:
		return "ok"
	case age < r.CacheTTL:
		return "warn"
	}
	return "over"
}

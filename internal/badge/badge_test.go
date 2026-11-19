package badge

import (
	"testing"
	"time"

	"pulse/internal/record"
)

// t0 is a whole multiple of 2 s, so every spinner shows its first frame.
var t0 = time.UnixMilli(1_794_000_000_000)

func ms(t time.Time) int64 { return t.UnixMilli() }

func TestBadgeLanes(t *testing.T) {
	cases := []struct {
		name string
		r    record.Record
		want string
	}{
		{"main fg agents", record.Record{State: "working", Main: true,
			Fg:     map[string]record.Fg{"a": {}},
			Agents: map[string]record.Agent{"b": {}, "c": {}}}, "⠋ ◐ ⣾2"},
		{"idle main with background", record.Record{State: "background",
			Background: []record.Bg{{}, {}, {}}}, "· ·3"},
		{"unsure background", record.Record{State: "unsure", BackgroundUncertain: true,
			Background: []record.Bg{{}, {}, {}}}, "· ·3?"},
		{"unsure alone", record.Record{State: "unsure", BackgroundUncertain: true}, "· ?"},
		{"blocked with shell", record.Record{State: "blocked", Fg: map[string]record.Fg{"a": {}}}, "! ◐"},
		{"rung, nothing else", record.Record{State: "blocked"}, "!"},
		{"waits on the person, a shell still open", record.Record{State: "person", Background: []record.Bg{{}}}, "◉ ·1"},
		{"awaiting", record.Record{State: "awaiting", LastRequest: ms(t0.Add(-4*time.Minute - 30*time.Second))}, "◆ 4m"},
		{"awaiting before any request", record.Record{State: "awaiting", Since: ms(t0.Add(-90 * time.Second))}, "◆ 1m"},
	}
	for _, c := range cases {
		if got := Badge(c.r, t0); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestSpinnersMoveWithTime(t *testing.T) {
	r := record.Record{State: "working", Main: true}
	if a, b := Badge(r, t0), Badge(r, t0.Add(time.Second)); a == b {
		t.Fatalf("main spinner did not move: %q", a)
	}
}

func TestSleepingCountsDownToSoonestCron(t *testing.T) {
	now := time.Date(2026, 11, 11, 20, 0, 30, 0, time.Local)
	r := record.Record{State: "sleeping", Crons: []record.Cron{
		{Schedule: "0 21 * * *"}, {Schedule: "12 20 * * *"}, {Schedule: "not a schedule"},
	}}
	if got := Badge(r, now); got != "☾12m" { // 11m30s, rounded up
		t.Fatalf("got %q", got)
	}
	if got := Badge(record.Record{State: "sleeping", Crons: []record.Cron{{Schedule: "nope"}}}, now); got != "☾" {
		t.Fatalf("got %q", got)
	}
}

func TestRollup(t *testing.T) {
	recs := []record.Record{
		{State: "awaiting"}, {State: "working", Main: true}, {State: "blocked"},
		{State: "awaiting"}, {State: "background", Background: []record.Bg{{}}}, {State: "person"},
	}
	if got := Rollup(recs, t0); got != "!1 ◉1 ◆2 ⠋ ∙" {
		t.Fatalf("got %q", got)
	}
	if got := Rollup(recs[1:2], t0); got != "⠋" {
		t.Fatalf("single: got %q", got)
	}
	if got := Rollup(nil, t0); got != "" {
		t.Fatalf("empty: got %q", got)
	}
}

func TestCacheLevel(t *testing.T) {
	ttl := int64(300_000)
	at := func(ago time.Duration) record.Record {
		return record.Record{CacheTTL: ttl, LastRequest: ms(t0.Add(-ago))}
	}
	if CacheLevel(at(3*time.Minute), t0) != "ok" || CacheLevel(at(4*time.Minute+30*time.Second), t0) != "warn" ||
		CacheLevel(at(6*time.Minute), t0) != "over" {
		t.Fatal("levels")
	}
	if CacheLevel(record.Record{CacheTTL: ttl}, t0) != "ok" {
		t.Fatal("no request yet is ok")
	}
}

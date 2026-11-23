package record

import (
	"encoding/json"
	"testing"
	"time"
)

func value(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

const two = `{
 "b": {"session":"b","state":"working","main":true,"seq":3,"since":1000,"lastRequest":900,"cacheTtl":300000,
       "tmux":{"socket":"/tmp/tmux-501/default","pane":"%2"},
       "fg":{"t1":{"tool":"Bash","command":"cargo test","startedAt":500}},
       "agents":{"t2":{"type":"Explore","description":"find it","startedAt":600}},
       "background":[{"id":"x","type":"shell","status":"running","description":"sleep 40","firstSeen":700}],
       "backgroundUncertain":false,
       "crons":[{"id":"c","schedule":"*/5 * * * *","recurring":true,"prompt":"p"}],
       "blocked":{"t1":{"reason":"permission: Bash","at":800}}},
 "a": {"session":"a","state":"awaiting","tmux":{"socket":"/tmp/tmux-501/default","pane":"%1"}},
 "other": {"session":"other","state":"awaiting","tmux":{"socket":"/tmp/tmux-501/work","pane":"%1"}},
 "none": {"session":"none","state":"awaiting","tmux":null}
}`

func TestDecodeKeepsOneServerSortedBySession(t *testing.T) {
	recs, _, err := Decode(value(t, two), "/tmp/tmux-501/default")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0].Session != "a" || recs[1].Session != "b" {
		t.Fatalf("got %+v", recs)
	}
	b := recs[1]
	if !b.Main || b.Seq != 3 || b.LastRequest != 900 || b.CacheTTL != 300000 || b.Tmux.Pane != "%2" {
		t.Fatalf("scalars: %+v", b)
	}
	if b.Fg["t1"].Command != "cargo test" || b.Agents["t2"].Type != "Explore" {
		t.Fatalf("lanes: %+v", b)
	}
	if b.Background[0].FirstSeen != 700 || b.Crons[0].Schedule != "*/5 * * * *" || b.Blocked["t1"].Reason != "permission: Bash" {
		t.Fatalf("lists: %+v", b)
	}
}

func TestDecodeNilIsNoSessions(t *testing.T) {
	recs, _, err := Decode(nil, "/tmp/tmux-501/default")
	if err != nil || len(recs) != 0 {
		t.Fatalf("got %v %v", recs, err)
	}
}

func TestSocketFromTmuxEnv(t *testing.T) {
	if got := Socket("/private/tmp/tmux-501/default,1234,0"); got != "/private/tmp/tmux-501/default" {
		t.Fatal(got)
	}
	if got := Socket(""); got != "" {
		t.Fatal(got)
	}
}

func TestDecodeSkipsOnlyTheRecordItCannotRead(t *testing.T) {
	v := value(t, `{
 "good": {"session":"good","state":"awaiting","tmux":{"socket":"/tmp/tmux-501/default","pane":"%1"}},
 "bad":  {"session":"bad","state":"background","subagents":{"x":{"type":"Explore","startedAt":1,"movedAt":1.5}},
          "tmux":{"socket":"/tmp/tmux-501/default","pane":"%2"}}
}`)
	recs, bad, err := Decode(v, "/tmp/tmux-501/default")
	if err != nil || bad != 1 || len(recs) != 1 || recs[0].Session != "good" {
		t.Fatalf("got %+v %v", recs, err)
	}
}

func TestCacheLeft(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	left := func(r Record) (time.Duration, bool) { return r.CacheLeft(now) }
	// comb's reading wins over the estimate from the last request
	if d, ok := left(Record{CacheTTL: 300_000, LastRequest: 1_000_000, Cache: &Cache{ExpiresAt: 1_000_000 + 53*60_000, TTL: 3_600_000}}); !ok || d != 53*time.Minute {
		t.Fatal("from expiresAt", d, ok)
	}
	// null expires_at is cold, and an expiry in the past is cold too
	if d, ok := left(Record{CacheTTL: 300_000, LastRequest: 1_000_000, Cache: &Cache{}}); !ok || d != 0 {
		t.Fatal("cold", d, ok)
	}
	if d, ok := left(Record{Cache: &Cache{ExpiresAt: 900_000}}); !ok || d > 0 {
		t.Fatal("past", d, ok)
	}
	// no reading from comb: the estimate; none of that either: unknown
	if d, ok := left(Record{CacheTTL: 300_000, LastRequest: 1_000_000 - 60_000}); !ok || d != 4*time.Minute {
		t.Fatal("fallback", d, ok)
	}
	if _, ok := left(Record{}); ok {
		t.Fatal("unknown")
	}
}

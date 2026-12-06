// Package record is the session record the pulse mod publishes to comb (plugin/hooks/lanes.ts record()).
package record

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

type Fg struct {
	Tool        string `json:"tool"`
	Command     string `json:"command"`
	Description string `json:"description"` // what the call says it does (Bash's description)
	Timeout     int64  `json:"timeout"`     // ms the call asked for; 0 for the session's default
	StartedAt   int64  `json:"startedAt"`
}

type Agent struct {
	Type        string `json:"type"`
	Description string `json:"description"`
	StartedAt   int64  `json:"startedAt"`
}

type Bg struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Description string `json:"description"`
	Command     string `json:"command"`
	AgentType   string `json:"agent_type"`
	FirstSeen   int64  `json:"firstSeen"`
	MovedAt     int64  `json:"movedAt"` // a shell's output file last written; 0 before a reading
}

type Cron struct {
	ID        string `json:"id"`
	Schedule  string `json:"schedule"`
	Recurring bool   `json:"recurring"`
	Prompt    string `json:"prompt"`
}

// Sub is a running subagent; Model is "" when it runs on its definition's default.
// Status and MovedAt come from the engine's agent list: MovedAt is when its token count last grew
// or it last asked the model, 0 before pulse saw it move.
type Sub struct {
	Type      string `json:"type"`
	Model     string `json:"model"`
	StartedAt int64  `json:"startedAt"`
	Status    string `json:"status"`
	MovedAt   int64  `json:"movedAt"`
}

type Tasks struct {
	Created   int `json:"created"`
	Completed int `json:"completed"`
}

// Context is the context window's fill; Tokens is 0 before the first reply.
type Context struct {
	Tokens int `json:"tokens"`
	Window int `json:"window"`
}

type Cause struct {
	Reason string `json:"reason"`
	At     int64  `json:"at"`
}

// Rang is the last bell the session rang; At is 0 when none since the person last prompted it.
type Rang struct {
	At       int64 `json:"at"`
	Critical bool  `json:"critical"`
}

type Tmux struct {
	Socket string `json:"socket"`
	Pane   string `json:"pane"`
}

// Cache is the prompt cache as comb reports it from the statusline. ExpiresAt is 0 when it is cold.
type Cache struct {
	ExpiresAt int64 `json:"expiresAt"`
	TTL       int64 `json:"ttl"`
	Warm      bool  `json:"warm"`
}

// CacheAlert is an actionable prompt-cache anomaly (used for hosts without a fixed TTL, like agy).
type CacheAlert struct {
	Kind   string `json:"kind"`   // "thrash" | "reheat"
	Detail string `json:"detail"` // human-readable finding for the inspection pane
}

// CacheLeft is how long the prompt cache has before it expires (zero when cold); false when
// there is no reading. comb's reading wins; without it, the last request plus the guessed lifetime.
func (r Record) CacheLeft(now time.Time) (time.Duration, bool) {
	if c := r.Cache; c != nil {
		if c.ExpiresAt == 0 {
			return 0, true
		}
		return time.UnixMilli(c.ExpiresAt).Sub(now), true
	}
	if r.LastRequest == 0 || r.CacheTTL == 0 {
		return 0, false
	}
	return time.Duration(r.CacheTTL)*time.Millisecond - now.Sub(time.UnixMilli(r.LastRequest)), true
}

// Times are epoch ms.
type Record struct {
	Session             string           `json:"session"`
	Host                string           `json:"host,omitempty"` // "" or "claude" for Claude Code; "agy" for Antigravity CLI
	Title               string           `json:"title"`
	Cwd                 string           `json:"cwd"`
	Branch              string           `json:"branch"`
	Tmux                *Tmux            `json:"tmux"`
	State               string           `json:"state"`
	Since               int64            `json:"since"`
	LastRequest         int64            `json:"lastRequest"`
	CacheTTL            int64            `json:"cacheTtl"`
	Cache               *Cache           `json:"cache"`                // comb's reading of the prompt cache; nil when it had none
	CacheAlert          *CacheAlert      `json:"cacheAlert,omitempty"` // actionable cache anomaly (thrashing, repeated cold re-prefills)
	BashTimeout         int64            `json:"bashTimeout"` // ms a Bash call without its own timeout may run
	Seq                 int64            `json:"seq"`
	Main                bool             `json:"main"`
	Compacting          int64            `json:"compacting"` // when a compaction began; 0 when none runs
	Peer                string           `json:"peer"`       // in state waiting: the agent or session it messaged
	Failed              string           `json:"failed"`     // in state failed: the API error
	Subagents           map[string]Sub   `json:"subagents"`  // every running subagent, by agent id
	Tasks               Tasks            `json:"tasks"`
	Keepalives          int              `json:"keepalives"` // keepalive turns pulse sent since the person's last prompt
	Handover            bool             `json:"handover"`   // the idle agent wrote a handover since the person's last prompt
	MayNeed             float64          `json:"mayNeed"`    // the judge's p that the last turn end waits on the person; 0 below its threshold
	StartedAt           int64            `json:"startedAt"`  // when the session began (its first launch, if resumed)
	Context             *Context         `json:"context"`
	Cost                float64          `json:"cost"` // USD so far
	Version             string           `json:"version"`
	Model               string           `json:"model"`
	Address             string           `json:"address"` // the name other agents message it by
	Fg                  map[string]Fg    `json:"fg"`
	Agents              map[string]Agent `json:"agents"`
	Background          []Bg             `json:"background"`
	BackgroundUncertain bool             `json:"backgroundUncertain"`
	Crons               []Cron           `json:"crons"`
	Blocked             map[string]Cause `json:"blocked"`
	Rang                Rang             `json:"rang"`
	Waits               string           `json:"waits"` // what the agent declared it waits on the person for (pulse_wait)
}

// Decode turns the SDK's value of pulse.sessions (nil when there are none) into the records
// of one tmux server, sorted by session id. Records from other servers or outside tmux are dropped.
// unreadable counts the records this binary could not parse, which are left out.
func Decode(v any, socket string) (recs []Record, unreadable int, err error) {
	if v == nil {
		return nil, 0, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, 0, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, 0, err
	}
	var out []Record
	for _, raw := range all {
		var r Record
		if json.Unmarshal(raw, &r) != nil {
			unreadable++ // one session publishing a field this binary cannot read must not hide the rest
			continue
		}
		if r.Tmux != nil && r.Tmux.Socket == socket {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Session < out[j].Session })
	return out, unreadable, nil
}

// Socket is the server socket path from a $TMUX value ("<socket>,<pid>,<session>").
func Socket(tmuxEnv string) string {
	return strings.SplitN(tmuxEnv, ",", 2)[0]
}

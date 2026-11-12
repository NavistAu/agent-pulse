package tui

import (
	"fmt"
	"math/rand/v2"
	"time"

	"pulse/internal/record"
	"pulse/internal/tmux"
)

// Sim stands in for comb with a busy, changing set of sessions, to judge the layout under load.
type Sim struct {
	start time.Time
	last  time.Time
	rng   *rand.Rand
	ss    []*simSess
	n     int
}

type simSess struct {
	rec      record.Record
	pane     tmux.Pane
	inTurn   bool
	turnEnd  time.Time
	nextTurn time.Time
	blockEnd time.Time
	compEnd  time.Time
	ends     map[string]time.Time
	beat     time.Time
	appear   time.Duration // after start; zero is from the beginning
	stallAt  time.Duration // heartbeat stops; zero never
	goneAt   time.Duration // removed; zero never
	sleeper  bool
}

var (
	simCmds = []string{"go test ./...", "rg -n TODO internal", "npm run build", "git log --oneline -20",
		"kubectl get pods -A", "pytest -x tests/", "cargo clippy --all-targets", "terraform plan -out plan",
		"ls -la plugin/bin", "curl -s localhost:8080/health", "mise run build", "go vet ./..."}
	simAgents = [][2]string{{"Explore", "map the auth flow"}, {"general-purpose", "review the diff for task 3"},
		{"Plan", "outline the schema migration"}, {"Explore", "find every caller of Render"},
		{"code-reviewer", "check the spec against main"}, {"Explore", "list plugins and their hooks"}}
	simBg = [][2]string{{"shell", "npm run dev"}, {"shell", "tail -f logs/app.log"}, {"shell", "ping -c 90 127.0.0.1"},
		{"subagent", "summarise the plugins"}, {"shell", "go test -count=20 ./..."}, {"monitor", "wait for CI"}}
)

func NewSim(now time.Time) *Sim {
	s := &Sim{start: now, last: now, rng: rand.New(rand.NewPCG(7, 11))}
	add := func(tsess string, win int, wname, name, cwd, branch string, f func(*simSess)) {
		s.n++
		ss := &simSess{pane: tmux.Pane{ID: fmt.Sprintf("%%%d", 100+s.n), Session: tsess, Window: win, WindowName: wname, Name: name},
			ends: map[string]time.Time{}}
		ss.rec = record.Record{Session: fmt.Sprintf("%08x-demo", s.rng.Uint32()), Cwd: cwd, Branch: branch,
			Tmux: &record.Tmux{Socket: "demo", Pane: ss.pane.ID}, CacheTTL: 300_000, Main: true}
		if f != nil {
			f(ss)
		}
		s.ss = append(s.ss, ss)
	}
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	add("dev", 1, "api", "api", "/Users/you/ws/shop/api", "orders-v2", nil)
	add("dev", 1, "api", "tests", "/Users/you/ws/shop/api", "orders-v2", func(ss *simSess) { ss.stallAt = 75 * time.Second; ss.goneAt = 110 * time.Second })
	add("dev", 2, "web", "web", "/Users/you/ws/shop/web", "main", func(ss *simSess) { ss.rec.Main = false; ss.rec.LastRequest = ago(150 * time.Second) })
	add("dev", 2, "web", "design", "/Users/you/ws/shop/web", "redesign", nil)
	add("dev", 3, "review", "review", "/Users/you/ws/shop", "main", func(ss *simSess) { ss.appear = 50 * time.Second })
	add("homelab", 1, "infra", "argus", "/Users/you/ws/homelab", "", nil)
	add("homelab", 1, "infra", "nightly", "/Users/you/ws/homelab", "", func(ss *simSess) {
		ss.sleeper, ss.rec.Main = true, false
		ss.rec.LastRequest = ago(4 * time.Minute)
		ss.rec.Crons = []record.Cron{{ID: "c1", Schedule: "*/15 * * * *", Recurring: true}}
	})
	add("notes", 1, "journal", "notes", "/Users/you/notes", "", func(ss *simSess) { ss.rec.Main = false; ss.rec.LastRequest = ago(260 * time.Second) })
	add("notes", 1, "journal", "scratch", "/Users/you/Scratch", "", func(ss *simSess) { ss.goneAt = 40 * time.Second })
	for _, ss := range s.ss {
		if ss.rec.Main {
			s.startTurn(ss, now)
		} else {
			ss.rec.Since = ss.rec.LastRequest
			ss.nextTurn = now.Add(time.Duration(30+s.rng.IntN(60)) * time.Second)
		}
	}
	return s
}

func (s *Sim) between(lo, hi int) time.Duration {
	return time.Duration(lo+s.rng.IntN(hi-lo+1)) * time.Second
}

func (s *Sim) startTurn(ss *simSess, now time.Time) {
	ss.inTurn, ss.rec.Main = true, true
	ss.turnEnd = now.Add(s.between(20, 80))
	ss.rec.LastRequest, ss.rec.Since = now.UnixMilli(), now.UnixMilli()
	if s.rng.IntN(4) == 0 { // the context is full: it compacts before it can carry on
		ss.rec.Compacting, ss.rec.Main = now.UnixMilli(), false
		ss.compEnd = now.Add(s.between(15, 40))
	}
}

func (s *Sim) id() string { s.n++; return fmt.Sprintf("t%d", s.n) }

// Step advances every session to now and returns the snapshot comb would hold.
func (s *Sim) Step(now time.Time) snapMsg {
	dt := now.Sub(s.last).Seconds()
	s.last = now
	p := func(perSec float64) bool { return s.rng.Float64() < perSec*dt }
	t := now.Sub(s.start)
	var recs []record.Record
	panes := map[string]tmux.Pane{}
	for _, ss := range s.ss {
		if t < ss.appear || (ss.goneAt > 0 && t >= ss.goneAt) {
			continue
		}
		if ss.appear > 0 && ss.rec.Since == 0 {
			s.startTurn(ss, now)
		}
		r := &ss.rec
		if ss.stallAt == 0 || t < ss.stallAt {
			if now.After(ss.beat) {
				r.Seq++
				ss.beat = now.Add(5 * time.Second)
			}
			s.advance(ss, now, p)
		}
		recs = append(recs, copyRec(*r))
		panes[ss.pane.ID] = ss.pane
	}
	return snapMsg{recs, panes, now}
}

func (s *Sim) advance(ss *simSess, now time.Time, p func(float64) bool) {
	r := &ss.rec
	for id, end := range ss.ends {
		if now.Before(end) {
			continue
		}
		delete(ss.ends, id)
		if _, ok := r.Fg[id]; ok {
			delete(r.Fg, id)
			r.LastRequest = now.UnixMilli()
		}
		delete(r.Agents, id)
		for i, b := range r.Background {
			if b.ID == id {
				r.Background = append(r.Background[:i:i], r.Background[i+1:]...)
				break
			}
		}
	}
	if len(r.Blocked) > 0 && now.After(ss.blockEnd) {
		r.Blocked = nil
	}
	if r.Compacting > 0 && now.After(ss.compEnd) {
		r.Compacting, r.Main = 0, true
		ss.turnEnd = ss.turnEnd.Add(now.Sub(time.UnixMilli(r.LastRequest)))
	}
	switch {
	case ss.sleeper, r.Compacting > 0:
	case ss.inTurn && len(r.Blocked) == 0:
		if len(r.Fg) == 0 && p(0.15) {
			id, d := s.id(), s.between(3, 18)
			if s.rng.IntN(12) == 0 {
				d = s.between(190, 260) // a long call
			}
			r.Fg = map[string]record.Fg{id: {Tool: "Bash", Command: simCmds[s.rng.IntN(len(simCmds))], StartedAt: now.UnixMilli()}}
			ss.ends[id] = now.Add(d)
		}
		if len(r.Agents) < 2 && p(0.02) {
			id, a := s.id(), simAgents[s.rng.IntN(len(simAgents))]
			if r.Agents == nil {
				r.Agents = map[string]record.Agent{}
			}
			r.Agents[id] = record.Agent{Type: a[0], Description: a[1], StartedAt: now.UnixMilli()}
			ss.ends[id] = now.Add(s.between(15, 70))
		}
		if len(r.Background) < 2 && p(0.008) {
			id, b := s.id(), simBg[s.rng.IntN(len(simBg))]
			r.Background = append(r.Background, record.Bg{ID: id, Type: b[0], Description: b[1], FirstSeen: now.UnixMilli()})
			ss.ends[id] = now.Add(s.between(40, 150))
		}
		if len(r.Fg) > 0 && p(0.01) {
			for id, f := range r.Fg {
				r.Blocked = map[string]record.Cause{id: {Reason: "permission: " + f.Tool + " " + f.Command, At: now.UnixMilli()}}
			}
			ss.blockEnd = now.Add(s.between(8, 30))
			ss.ends[firstKey(r.Fg)] = ss.ends[firstKey(r.Fg)].Add(ss.blockEnd.Sub(now))
		}
		r.Main = len(r.Fg) == 0
		if now.After(ss.turnEnd) && len(r.Fg) == 0 && len(r.Agents) == 0 {
			ss.inTurn, r.Main = false, false
			r.LastRequest, r.Since = now.UnixMilli(), now.UnixMilli()
			ss.nextTurn = now.Add(s.between(45, 180))
		}
	case !ss.inTurn && now.After(ss.nextTurn):
		s.startTurn(ss, now)
	}
	prev := r.State
	switch {
	case len(r.Blocked) > 0:
		r.State = "blocked"
	case ss.inTurn:
		r.State = "working"
	case len(r.Background) > 0:
		r.State = "background"
	case len(r.Crons) > 0:
		r.State = "sleeping"
	default:
		r.State = "awaiting"
	}
	if r.State != prev && prev != "" {
		r.Since = now.UnixMilli()
	}
}

func firstKey[V any](m map[string]V) string {
	for k := range m {
		return k
	}
	return ""
}

// copyRec detaches a record's maps and slices so the view never sees the simulator mutate them.
func copyRec(r record.Record) record.Record {
	r.Fg = copyMap(r.Fg)
	r.Agents = copyMap(r.Agents)
	r.Blocked = copyMap(r.Blocked)
	r.Background = append([]record.Bg(nil), r.Background...)
	return r
}

func copyMap[V any](m map[string]V) map[string]V {
	if m == nil {
		return nil
	}
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

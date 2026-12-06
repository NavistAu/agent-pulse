// The session's lanes and the state they derive. Pure: no `$`, so every rule here is tested
// directly; register.ts feeds it events and publishes what it derives.
import type { AgentRun, BgTask, Call, Cause, Cron, Fg, Lanes, State, Sub } from '../types'

export type { AgentRun, BgTask, Call, Cause, Cron, Fg, Lanes, State, Sub }

export const MAIN = 'main' // the main agent's key wherever an agent is named
export const PERSON = 'person' // owner of a cause only the person clears (pulse_ring)
export const DEBOUNCE = 1000 // a blocker shows only after this long: another hook may answer it first

export const empty = (): Lanes => ({
  main: false, turns: {}, stopped: false, calls: {}, fg: {}, agents: {},
  background: [], crons: [], uncertain: false, blocked: {}, lastRequest: 0, title: '',
})

export function turnStart(l: Lanes, agent: string, turn: string) {
  l.turns[agent] = turn
  if (agent !== MAIN) return
  l.main = true
  l.stopped = false
  delete l.peer
  delete l.failed
}

export function step(l: Lanes, agent: string, now: number) {
  if (agent !== MAIN) return
  l.main = true
  l.lastRequest = Math.max(l.lastRequest, now)
}

// The agent's turn ended: nothing it began in that turn can still be running or waiting.
// A subagent's turn start may go unheard (its calls then carry turn ''), so its end clears all it owns.
export function turnEnd(l: Lanes, agent: string, turn: string) {
  const ownedHere = (x: { agent?: string; turn: string }) =>
    (x.agent ?? MAIN) === agent && (agent !== MAIN || x.turn === turn)
  for (const [id, c] of Object.entries(l.blocked)) if (ownedHere(c)) delete l.blocked[id]
  for (const [id, c] of Object.entries(l.calls)) if (ownedHere(c)) delete l.calls[id]
  if (agent !== MAIN) { delete l.turns[agent]; return }
  for (const [id, f] of Object.entries(l.fg)) if (f.turn === turn) delete l.fg[id]
  for (const [id, a] of Object.entries(l.agents)) if (a.turn === turn) delete l.agents[id]
  l.main = false
  if (!l.stopped) l.uncertain = true
}

const field = (input: unknown, key: string): unknown =>
  input && typeof input === 'object' ? (input as Record<string, unknown>)[key] : undefined

// Key order must not matter when comparing a call's input with a permission request's.
const canon = (v: unknown): string =>
  JSON.stringify(v, (_k, x) =>
    x && typeof x === 'object' && !Array.isArray(x)
      ? Object.fromEntries(Object.entries(x as Record<string, unknown>).sort(([a], [b]) => (a < b ? -1 : 1)))
      : x) ?? ''

// FNV-1a of the canonical input: a few bytes in the lanes (persisted every heartbeat) instead of whole Write payloads.
const inputKey = (v: unknown): string => {
  let h = 0x811c9dc5
  for (const ch of canon(v)) h = Math.imul(h ^ ch.charCodeAt(0), 0x01000193)
  return (h >>> 0).toString(16)
}

export function callStart(l: Lanes, id: string, agent: string, tool: string, input: unknown, now: number) {
  const turn = l.turns[agent] ?? ''
  l.calls[id] = { tool, key: inputKey(input), agent, turn, startedAt: now }
  if (agent !== MAIN) return
  // Only the turn's last call counts: work after the message means it did not end the turn to wait.
  if (tool === 'SendMessage') l.peer = String(field(input, 'to') ?? 'a peer')
  else delete l.peer
  if (tool === 'Agent') {
    const model = field(input, 'model')
    if (typeof model === 'string') (l.models ??= {})[String(field(input, 'subagent_type') ?? 'general-purpose')] = model
    if (field(input, 'run_in_background') === true) return // it shows up in Stop.background_tasks
    l.agents[id] = {
      type: String(field(input, 'subagent_type') ?? 'general-purpose'),
      description: String(field(input, 'description') ?? ''),
      startedAt: now, turn,
    }
    return
  }
  const command = field(input, 'command')
  const description = field(input, 'description')
  const timeout = field(input, 'timeout')
  l.fg[id] = {
    tool, ...(typeof command === 'string' ? { command } : {}), ...(typeof description === 'string' ? { description } : {}),
    ...(typeof timeout === 'number' ? { timeout } : {}), startedAt: now, turn,
  }
  if (tool === 'AskUserQuestion') l.blocked[id] = { reason: 'question', agent, turn, visibleAt: now + DEBOUNCE }
  if (tool === 'ExitPlanMode') l.blocked[id] = { reason: 'plan', agent, turn, visibleAt: now + DEBOUNCE }
}

// The call settled (answered, denied or thrown). `result` is the tool's own result, if any.
export function callEnd(l: Lanes, id: string, result: unknown, now: number) {
  const fg = l.fg[id]
  delete l.calls[id]
  delete l.fg[id]
  delete l.agents[id]
  delete l.blocked[id]
  const bg = field(result, 'backgroundTaskId')
  if (typeof bg === 'string' && !l.background.some(b => b.id === bg)) {
    const command = fg?.command ?? ''
    l.background.push({ id: bg, type: 'shell', status: 'running', description: command, command, firstSeen: now })
  }
}

// Subagents, foreground or background, main's or nested, live from SubagentStart/Stop. The model is
// the one its Agent call asked for, if any ('' when it runs on its definition's default).
export function subagentStart(l: Lanes, id: string, type: string, now: number) {
  const model = l.models?.[type] ?? ''
  if (l.models) delete l.models[type]
  ;(l.subagents ??= {})[id] = { type, model, startedAt: now }
}

export function subagentStop(l: Lanes, id: string) {
  if (l.subagents) delete l.subagents[id]
}

export const REAP_AFTER = 30_000 // a subagent the engine does not list yet may only just have started

const ENDED = new Set(['completed', 'failed', 'killed'])

// The engine's own list of agents is the truth about subagents; the Subagent events only add the
// model asked for. A subagent interrupted mid-tool, or lost to a reload, ends with no SubagentStop,
// and one started across a reload has no SubagentStart: the list settles both. One it lists as
// ended, or no longer lists, goes; one it lists live that pulse never heard start joins.
// Each takes the engine's status, and moves when its transcript is written (`written`, by agent id):
// the list carries no token count or request time for a background subagent.
export function syncSubagents(l: Lanes, listed: readonly { id: string; status: string; type: string }[], now: number, written: Readonly<Record<string, number>> = {}) {
  const subs = (l.subagents ??= {})
  const live = new Map(listed.filter(a => a.type !== 'teammate' && !ENDED.has(a.status)).map(a => [a.id, a]))
  for (const [id, s] of Object.entries(subs)) if (!live.has(id) && now - s.startedAt > REAP_AFTER) delete subs[id]
  for (const [id, a] of live) {
    const s = (subs[id] ??= { type: a.type, model: '', startedAt: written[id] ?? now })
    s.status = a.status
    if (written[id]) s.movedAt = Math.floor(Math.max(s.movedAt ?? 0, written[id])) // floor: lanes saved before 0.4.7 hold a fraction
  }
}

// A background shell moves when its output file is written (`written`, by task id).
export function syncShells(l: Lanes, written: Readonly<Record<string, number>>) {
  for (const b of l.background) if (written[b.id]) b.movedAt = Math.max(b.movedAt ?? 0, written[b.id]!)
}

// Work with no sign of motion for HUNG_AFTER is likely hung: measured, a healthy subagent or shell
// goes over 11 minutes without a write about once in a thousand gaps (design doc §1).
export const HUNG_AFTER = 60 * 60_000

// The background shells and subagents with no write for HUNG_AFTER, newest-silent first: what the
// person should hear about before an agent says nothing is running. No reading yet is no evidence.
export function hungWork(l: Lanes, now: number): string[] {
  const out: [number, string][] = []
  for (const b of l.background) {
    if (b.type === 'monitor' || !b.movedAt || now - b.movedAt < HUNG_AFTER) continue
    out.push([b.movedAt, `${b.type} ${b.id} (${(b.command || b.description).slice(0, 80)})`])
  }
  for (const [id, s] of Object.entries(l.subagents ?? {})) {
    if (!s.movedAt || now - s.movedAt < HUNG_AFTER) continue
    out.push([s.movedAt, `subagent ${id} (${s.type})`])
  }
  return out.sort((a, b) => b[0] - a[0]).map(([at, what]) => `${what}: no output for ${Math.round((now - at) / 60_000)} min`)
}

export function failure(l: Lanes, error: string) {
  l.failed = error || 'error'
}

export function task(l: Lanes, done: boolean) {
  const t = (l.tasks ??= { created: 0, completed: 0 })
  if (done) t.completed++
  else t.created++
}

// The prompt cache as comb reports it (Claude Code's statusline `prompt_cache`), times in epoch ms.
// expiresAt is null when the cache is cold.
export type Cache = { expiresAt: number | null; ttl: number; warm: boolean }

// What `comb get <sid>.prompt_cache -f json` printed, as a Cache; undefined when comb had nothing
// (`null`, no statusline yet, comb down, unreadable): the caller then estimates.
export function parseCache(text: string | undefined): Cache | undefined {
  let v: { expires_at?: unknown; ttl?: unknown; warm?: unknown } | null
  try { v = text ? JSON.parse(text) : null } catch { return undefined }
  const m = typeof v?.ttl === 'string' ? /^(\d+)([smh])$/.exec(v.ttl) : null
  if (!v || !m) return undefined
  const expires = typeof v.expires_at === 'number' ? v.expires_at * 1000 : null
  return { expiresAt: expires, ttl: Number(m[1]) * { s: 1000, m: 60_000, h: 3_600_000 }[m[2] as 's' | 'm' | 'h'], warm: v.warm === true }
}

// When the cache expires: comb's word (0 when cold), else the last request plus the guessed lifetime.
export const expiry = (l: Lanes, ttl: number, cache?: Cache) => cache ? cache.expiresAt ?? 0 : l.lastRequest + ttl

export const KEEP_BEFORE = 5 * 60_000 // send a keepalive when the cache has this long left
export const KEEP_FOR = 4 * 60 * 60_000 // and stop keeping it warm once the wait is this old

// A keepalive is due when the main loop waits on its own unbounded work (background shells,
// monitors or subagents, or a peer's reply) and its cache is about to expire: once per cache
// lifetime (lastRequest moves when the keepalive turn runs), and for KEEP_FOR at most, counted in
// keepalives since the person's last prompt (a keepalive turn restarts the state's own `since`).
export function keepaliveDue(l: Lanes, state: State, ttl: number, now: number, cache?: Cache): boolean {
  if (state !== 'background' && state !== 'waiting') return false
  if (!l.lastRequest || (l.keepalive?.count ?? 0) >= Math.max(1, Math.floor(KEEP_FOR / ttl))) return false
  const left = expiry(l, ttl, cache) - now
  if (left <= 0 || left > Math.min(KEEP_BEFORE, ttl / 5)) return false
  // a warm cache does not make a hung shell finish: wait only on work that still moves
  const pieces = l.background.filter(b => b.type !== 'monitor').length + Object.keys(l.subagents ?? {}).length
  if (state === 'background' && pieces && pieces === hungWork(l, now).length && !l.background.some(b => b.type === 'monitor')) return false
  return !l.keepalive || l.keepalive.at < l.lastRequest
}

// Above this, half of idle sessions come back and a cold return (a 2× write of the whole context)
// costs more than a handover and a fresh start; below it, few return and a rebuild is cheap (design doc §3).
export const HANDOVER_ABOVE = 100_000

export type Decision = 'keepalive' | 'handover' | 'cold'

// What the cache policy does as an idle session's cache is about to expire: once per cache lifetime,
// in the last KEEP_BEFORE. Keep warm what its own moving work will use again soon; have a big
// context write a handover once (its turn also keeps the cache warm another hour); let the rest go cold.
export function decide(l: Lanes, state: State, ttl: number, now: number, context: number, parked: boolean, cache?: Cache): Decision | undefined {
  if (state === 'working' || state === 'blocked' || !l.lastRequest || l.policyAt === l.lastRequest) return undefined
  const left = expiry(l, ttl, cache) - now
  if (left <= 0 || left > Math.min(KEEP_BEFORE, ttl / 5)) return undefined
  l.policyAt = l.lastRequest
  if (parked) return 'cold'
  if (keepaliveDue(l, state, ttl, now, cache)) return 'keepalive'
  return context >= HANDOVER_ABOVE && !l.handover ? 'handover' : 'cold'
}

export function keepaliveSent(l: Lanes, now: number) {
  l.keepalive = { count: (l.keepalive?.count ?? 0) + 1, at: now }
}

export function derive(l: Lanes, now: number): State {
  if (Object.values(l.blocked).some(c => c.visibleAt <= now)) return 'blocked'
  if (l.main || l.compacting || Object.keys(l.fg).length || Object.keys(l.agents).length) return 'working'
  if (l.waits) return 'person' // over its own background work: that is not what it waits on
  if (l.failed) return 'failed'
  if (l.uncertain) return 'unsure'
  if (l.background.length || Object.keys(l.subagents ?? {}).length) return 'background'
  if (l.crons.length) return 'sleeping'
  if (l.peer) return 'waiting'
  return 'awaiting'
}

type TaskIn = Omit<BgTask, 'firstSeen'>

// The engine's own lists at a Stop replace ours wholesale, so they cannot drift.
export function stop(l: Lanes, tasks: readonly TaskIn[], crons: readonly Cron[], now: number) {
  const seen = new Map(l.background.map(b => [b.id, b]))
  const gone = new Set(l.background.map(b => b.id))
  for (const t of tasks) gone.delete(t.id)
  l.background = tasks.map(t => {
    const was = seen.get(t.id)
    return { ...t, firstSeen: was?.firstSeen ?? now, ...(was?.movedAt ? { movedAt: was.movedAt } : {}) }
  })
  l.crons = crons.map(c => ({ id: c.id, schedule: c.schedule, recurring: c.recurring, prompt: c.prompt }))
  l.uncertain = false
  l.stopped = true
  for (const [id, c] of Object.entries(l.blocked)) if (gone.has(c.agent)) delete l.blocked[id]
}

// Returns the id of the cause it added, if any, so a hook beneath that answers can take it back.
export function permissionAsked(l: Lanes, agent: string, tool: string, input: unknown, now: number): string | undefined {
  const same = Object.entries(l.calls)
    .filter(([, c]) => c.agent === agent && c.tool === tool)
    .sort(([, a], [, b]) => b.startedAt - a.startedAt)
  const key = inputKey(input)
  const exact = same.filter(([, c]) => c.key === key)
  const free = ([id]: [string, unknown]) => !l.blocked[id]
  // Exact matches all holding a cause already (a question's or plan's own PermissionRequest): nothing new.
  if (exact.length && !exact.some(free)) return undefined
  // shortcut: a hook that rewrote the input (e.g. a wrapper rewriting rm → trash) defeats the exact match; newest same-tool call is the best guess.
  const id = (exact.find(free) ?? same.find(free))?.[0] ?? `perm:${agent}:${now}`
  l.blocked[id] = { reason: `permission: ${tool}`, agent, turn: l.turns[agent] ?? '', visibleAt: now + DEBOUNCE }
  return id
}

export function permissionDenied(l: Lanes, toolUseId: string) {
  delete l.blocked[toolUseId]
}

const elicitKey = (server: string, id?: string) => `elicit:${server}:${id ?? ''}`

// Returns its cause's id. Debounced like a permission: another hook may answer it first.
export function elicitation(l: Lanes, agent: string, server: string, id: string | undefined, now: number): string {
  const k = elicitKey(server, id)
  l.blocked[k] = { reason: `input: ${server}`, agent, turn: l.turns[agent] ?? '', visibleAt: now + DEBOUNCE }
  return k
}

export function elicitationDone(l: Lanes, server: string, id: string | undefined) {
  delete l.blocked[elicitKey(server, id)]
}

export function ring(l: Lanes, reason: string, now: number) {
  l.blocked.ring = { reason, agent: PERSON, turn: '', visibleAt: now }
}

// The agent says it cannot go on without the person: a trust, a UAT, an answer. Not an alarm (ring):
// it shows once the turn ends, and no keepalive is spent on it.
export function waitOn(l: Lanes, reason: string, now: number) {
  l.waits = { reason, at: now }
}

export function personPrompted(l: Lanes) {
  delete l.waits
  delete l.blocked.ring
  delete l.peer
  delete l.belled
  delete l.keepalive
  delete l.handover // the person came back to this session: its handover is stale
  delete l.judging
  delete l.mayNeed
  delete l.rang // the person answered it: nobody need ask which agent rang
}

// `belled`: the normal bell already rang since the person's last prompt; it does not ring again.
export function bell(prev: State | undefined, next: State, belled = false): 'normal' | 'critical' | undefined {
  if (prev === undefined || prev === next) return undefined
  if (next === 'blocked' || next === 'failed' || next === 'person') return 'critical'
  if (next === 'awaiting' && !belled) return 'normal'
  return undefined
}

export type Meta = {
  session: string; cwd: string; branch: string
  tmux: { socket: string; pane: string } | null
  since: number; seq: number; cacheTtl: number
  cache?: Cache // comb's reading of the prompt cache; absent when it had none (then cacheTtl is a guess)
  bashTimeout?: number // ms a Bash call runs before it is killed, when it asks for no timeout of its own
  // The session's own figures, absent when the engine would not say.
  startedAt?: number; context?: { tokens?: number; window: number }; cost?: number; version?: string; model?: string; address?: string
}

// What comb holds for the session: the spec's record. `calls`, `turns` and `stopped` stay inside.
export function record(l: Lanes, m: Meta, now: number) {
  const visible = Object.fromEntries(
    Object.entries(l.blocked).filter(([, c]) => c.visibleAt <= now).map(([id, c]) => [id, { reason: c.reason, at: c.visibleAt }]))
  return {
    ...m, title: l.title, state: derive(l, now), lastRequest: l.lastRequest,
    main: l.main, compacting: l.compacting ?? 0, peer: l.peer ?? '', failed: l.failed ?? '',
    subagents: l.subagents ?? {}, keepalives: l.keepalive?.count ?? 0, tasks: l.tasks ?? { created: 0, completed: 0 }, fg: l.fg, agents: l.agents, background: l.background,
    backgroundUncertain: l.uncertain, crons: l.crons, blocked: visible, rang: l.rang ?? { at: 0, critical: false }, waits: l.waits?.reason ?? '',
    handover: l.handover === 'written', mayNeed: l.mayNeed ?? 0,
  }
}

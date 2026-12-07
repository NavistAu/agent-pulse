// Wiring: engine events into the lanes, the lanes into one serial publish queue that writes the
// session's record to comb and rings the bells. Every rule about state lives in lanes.ts.
import type { EngineInterface, ProcessRunInit, Register, Timer } from 'claude-code'

import {
  bell, callEnd, callStart, DEBOUNCE, decide, derive, elicitation, elicitationDone, empty, failure, keepaliveDue, keepaliveSent, MAIN, parseCache, permissionAsked,
  permissionDenied, personPrompted, syncSubagents, syncShells, hungWork, record, ring, waitOn, step, stop, subagentStart, subagentStop, task, turnEnd, turnStart,
  type Cache, type Lanes, type State,
} from './lanes'
import { datasetEntry, DEFAULT_JUDGE_MODEL, judgeBody, judged, judgeHeaders, parseThreshold, parseTimeoutMs, wouldAsk } from './judge'

const LANES = { plugin: 'pulse', key: 'lanes' } as const
const PUBLISHED = { plugin: 'pulse', key: 'published' } as const
const GENERATION = { plugin: 'pulse', key: 'generation' } as const
// A `-p` run or the SDK: no person at its prompt, and it often runs inside another agent's pane
// (inheriting TMUX_PANE). It publishes nothing: no record, bells, toasts or prompts.
const UNATTENDED = { plugin: 'pulse', key: 'unattended' } as const
const HEARTBEAT = 5000
const TTL = '15s' // comb drops a session that stops renewing within ~2× this
// The prompt cache's lifetime, as the engine picks it: an hour when ENABLE_PROMPT_CACHING_1H is set
// and FORCE_PROMPT_CACHING_5M is not. Only the fallback, for when comb has no reading of the cache
// (claude-comb's `claude.cache` is the truth). shortcut: reads the switches, not
// the engine's choice; drop this once comb's reading is always there.
async function cacheTtl($: EngineInterface) {
  const on = (v?: string) => !!v && v !== '0' && v !== 'false'
  return on(await $.env.get('ENABLE_PROMPT_CACHING_1H')) && !on(await $.env.get('FORCE_PROMPT_CACHING_5M'))
    ? 60 * 60_000 : 5 * 60_000
}

// Module state: reset by a reload, restored from $.state by the first hook to run (`ready`).
let L: Lanes = empty()
let published: { state: State; since: number; seq: number; toast?: string } | undefined
let ready: Promise<void> | undefined
let ownTurn = false // the main turn pulse itself prompted (keepalive, handover): its answer is no ask
let unattended = false
const ended = new Set<string>() // sessions whose node session.end removed: never published again
let counter = 0
let tty: string | undefined
let branch: string | undefined
let heartbeat: Timer | undefined
let lastCache: Cache | undefined // comb's reading at the last heartbeat; this one's record carries it
let version: string | undefined
// Which load of this mod this is. A reload starts a new one, but the old one's heartbeat timer keeps
// firing: each publish checks it is still the newest load, else stops, so two never take turns.
let generation = 0

const key = (session: string) => `pulse.sessions.${session}`
const ok = (r?: { exitCode: number }) => r?.exitCode === 0
// Every command pulse runs is short; one that cannot start or hangs is no result, not a throw.
const run = ($: EngineInterface, argv: string[], init?: ProcessRunInit) =>
  $.process.run(argv, { timeoutMs: 3000, ...init }).catch(() => undefined)

async function load($: EngineInterface) {
  L = (await $.state.get(LANES)).value ?? empty()
  published = (await $.state.get(PUBLISHED)).value ?? undefined
  unattended = (await $.state.get(UNATTENDED)).value === true // a reload keeps it
  // A blocker saved still inside its debounce lost its timer with the reload.
  const now = await $.clock.now()
  for (const c of Object.values(L.blocked)) if (c.visibleAt > now) $.clock.after(c.visibleAt - now + 50, () => void publish($))
}
const loadOnce = ($: EngineInterface) => (ready ??= load($).catch(() => {}))

async function paneInfo($: EngineInterface) {
  const pane = await $.env.get('TMUX_PANE')
  const tmux = await $.env.get('TMUX')
  return pane && tmux ? { pane, socket: tmux.split(',')[0]! } : null
}

async function ringBell($: EngineInterface) {
  const t = await paneInfo($)
  if (!t) return
  if (tty === undefined) {
    const r = await run($, ['tmux', '-S', t.socket, 'display-message', '-p', '-t', t.pane, '#{pane_tty}'])
    tty = ok(r) ? r!.stdout.trim() : ''
  }
  if (tty) await $.fs.write(tty, '\x07')
}

// The person set this pane aside: parked it (@pulse_idle, M-i) or collapsed it (@precollapse_h, M-m).
// It still rings for what blocks on them, never for done, and is never kept warm.
async function parked($: EngineInterface) {
  const t = await paneInfo($)
  if (!t) return false
  const r = await run($, ['tmux', '-S', t.socket, 'display-message', '-p', '-t', t.pane, '#{@pulse_idle}|#{@precollapse_h}'])
  const [idle, collapsed] = ok(r) ? r!.stdout.trim().split('|') : []
  return idle === '1' || !!collapsed
}

// Optional file-based toast queue (enabled when PULSE_TOAST_DIR is set).
async function toast($: EngineInterface, pane: string, args: string[]) {
  const dir = (await $.env.get('PULSE_TOAST_DIR'))?.trim()
  if (!dir) return
  const id = pane.replace('%', '')
  await $.fs.write(`${dir}/pulse-${id}-${await $.clock.now()}-${counter++}.req`,
    ['', ...args, '--group', `pulse-${id}`].join('\n') + '\n')
}

// Shows the reason, or with none removes the toast.
async function setToast($: EngineInterface, reason: string | undefined) {
  const t = await paneInfo($)
  if (!t) return
  await toast($, t.pane, reason === undefined
    ? ['--remove']
    : ['--title', 'Claude needs you', '--message', reason.slice(0, 300), '--sound', 'Glass', '--ignore-dnd'])
}

// The tmux side: the popup and sidebar keys and the window colours, with this plugin's binary path
// baked in (the tmux server cannot see the plugin's environment).
export function tmuxConf(root: string) {
  return [
    '# pulse: written by the mod at each session start; sourced from tmux.conf.local.',
    '# Windows get @pulse_colour and @pulse_colour_text for the tab formats.',
    '',
    `%hidden PULSE="${root}/bin/pulse"`,
    '',
    `bind -N '[120 Pane tools] pulse: park this agent (idle on purpose), or unpark it' -n M-i run -b "$PULSE park #{pane_id}"`,
    `bind -N '[250 Window] pulse sidebar' -n C-M-s run -b "$PULSE sidebar"`,
    `bind -N '[350 Session] pulse sidebar, every window' s run -b "$PULSE sidebar --all"`,
    `bind -N '[350 Session] pulse popup' C-p display-popup -E -w 90% -h 70% "$PULSE tui --popup"`,
    '',
    `set-hook -g after-new-window[71] "run -b '$PULSE colours'"`,
    `set-hook -g window-unlinked[71] "run -b '$PULSE colours'"`,
    `run -b "$PULSE colours"`,
    '',
  ].join('\n')
}

// The cache policy's log, one file per session so sessions never race: what it would have done, and
// what then happened (the person's next prompt, a compaction), to check it before it acts.
async function logPolicy($: EngineInterface, entry: Record<string, unknown>) {
  const home = await $.env.get('HOME')
  if (!home) return
  const path = `${home}/.local/state/pulse/policy/${await $.session.id()}.jsonl`
  const old = await $.fs.read(path).catch(() => '')
  await $.fs.write(path, old + JSON.stringify({ at: await $.clock.now(), ...entry }) + '\n')
}

// An idle agent's handover, where the sidebar's fresh-session key reads it: `<state>/handover/<session>.md`.
async function saveHandover($: EngineInterface, text: string) {
  const home = await $.env.get('HOME')
  if (!home) return
  const id = await $.session.id()
  await $.fs.write(`${home}/.local/state/pulse/handover/${id}.md`,
    `<!-- pulse handover from ${await $.session.cwd()}, session ${id} (claude --resume ${id}) -->\n\n${text.trim()}\n`)
  await change($, () => { if (L.handover === 'asked') L.handover = 'written' })
}

// The Jev dry run's log: one line per would-be request, with the masked message, so the person can
// count calls and cost and read exactly what would leave. Local only.
async function logJudge($: EngineInterface, ask: { state: { message: string }; tokens: number }, answer: Record<string, unknown>) {
  const home = await $.env.get('HOME')
  if (!home) return
  const path = `${home}/.local/state/pulse/judge/${await $.session.id()}.jsonl`
  const old = await $.fs.read(path).catch(() => '')
  await $.fs.write(path, old + JSON.stringify({ at: await $.clock.now(), cwd: await $.session.cwd(), tokens: ask.tokens, message: ask.state.message, ...answer }) + '\n')
}

// Opt-in Kev-native dataset collection when PULSE_DATASET_DIR is set.
async function appendDataset($: EngineInterface, answer: string, signal: string, judgeP?: number) {
  const dir = (await $.env.get('PULSE_DATASET_DIR'))?.trim()
  if (!dir) return
  const now = await $.clock.now()
  const day = new Date(now).toISOString().slice(0, 10)
  const line = datasetEntry(answer, {
    session: await $.session.id(),
    state: published?.state ?? 'awaiting',
    subagents: Object.keys(L.subagents ?? {}).length,
    background: L.background.length,
    signal,
    at: now,
    judgeP,
  })
  if (!line) return
  const path = `${dir}/${day}.jsonl`
  const old = await $.fs.read(path).catch(() => '')
  await $.fs.write(path, old + line + '\n')
}

// Asks the judge about one main turn end, off the turn's path: nothing waits on it. A late answer,
// after a newer turn or the person's prompt, is dropped; a failure or timeout shows nothing.
async function judge($: EngineInterface, ask: { state: { message: string }; tokens: number }, turn: string) {
  const env = await $.env.get('PULSE_JUDGE')
  if (env === '0') return logJudge($, ask, { off: true })
  const url = (await $.env.get('PULSE_JUDGE_URL'))?.trim()
  if (!url || url === '0' || url.toLowerCase() === 'off') {
    await appendDataset($, ask.state.message, 'turn_end').catch(() => {})
    return
  }
  const model = (await $.env.get('PULSE_JUDGE_MODEL'))?.trim() || DEFAULT_JUDGE_MODEL
  const apiKey = await $.env.get('PULSE_JUDGE_API_KEY')
  const threshold = parseThreshold(await $.env.get('PULSE_JUDGE_THRESHOLD'))
  const timeoutMs = parseTimeoutMs(await $.env.get('PULSE_JUDGE_TIMEOUT'))
  const started = await $.clock.now()
  const res = await Promise.race([
    $.http.fetch(url, { method: 'POST', headers: judgeHeaders(apiKey), body: judgeBody(ask.state, model) }).catch(() => undefined),
    $.clock.sleep(timeoutMs).then(() => undefined),
  ])
  const p = res?.ok ? judged(res.text) : undefined
  const ms = (await $.clock.now()) - started
  await logJudge($, ask, p === undefined ? { failed: res ? `HTTP ${res.status}` : 'no answer', ms } : { p, ms }).catch(() => {})
  await appendDataset($, ask.state.message, 'turn_end', p).catch(() => {})
  if (p === undefined || p < threshold) return
  await change($, () => { if (L.judging === turn) L.mayNeed = p })
}

// `<state>/exited/<session>`, empty: the sidebar forgets a remembered session marked since it was last seen.
async function markExited($: EngineInterface, session: string) {
  const home = await $.env.get('HOME')
  if (home) await $.fs.write(`${home}/.local/state/pulse/exited/${session}`, '')
}

async function writeTmuxConf($: EngineInterface) {
  const home = await $.env.get('HOME')
  if (!home) return
  const path = `${home}/.local/state/pulse/pulse.tmux`
  const text = tmuxConf($.plugin.root)
  if (await $.fs.read(path).catch(() => undefined) === text) return
  await $.fs.write(path, text)
}

// One publish at a time; snapshots asked for meanwhile coalesce into one more run.
let running: Promise<void> | undefined
let again = false

function publish($: EngineInterface): Promise<void> {
  if (running) { again = true; return running }
  running = (async () => {
    do {
      again = false
      await publishOnce($).catch(() => {}) // shortcut: a failed put waits for the next heartbeat
    } while (again)
    running = undefined
  })()
  return running
}

async function publishOnce($: EngineInterface) {
  await loadOnce($)
  if (unattended) return
  if (generation && ((await $.state.get(GENERATION)).value ?? 0) !== generation) {
    heartbeat?.cancel()
    heartbeat = undefined
    return
  }
  const session = await $.session.id()
  if (ended.has(session)) return // a heartbeat or a late publish after session.end: the id is still the old one
  const now = await $.clock.now()
  const listed = await $.agent.list().catch(() => undefined) // none read: keep what the events said
  if (listed) syncSubagents(L, listed, now, listed.length ? await subagentWrites($) : {})
  if (L.background.length) syncShells(L, await shellWrites($))
  const state = derive(L, now)
  const prev = published?.state
  const toasted = published?.toast
  const since = prev === state ? published!.since : now
  const cwd = await $.session.cwd()
  if (branch === undefined) {
    const r = await run($, ['git', 'rev-parse', '--abbrev-ref', 'HEAD'], { cwd })
    branch = ok(r) ? r!.stdout.trim() : ''
  }
  const seq = (published?.seq ?? 0) + 1
  version ??= await $.session.version().then(v => v.version, () => undefined)
  const address = await ownAddress($)
  const usage = await $.session.usage().catch(() => undefined)
  const model = await $.session.model().catch(() => undefined)
  const b = bell(prev, state, L.belled)
  if (b === 'normal') L.belled = true
  const rings = b === 'critical' || (b === 'normal' && !await parked($))
  if (rings) L.rang = { at: now, critical: b === 'critical' } // in this record, so the sidebar can say who rang
  const rec = record(L, {
    session, cwd, branch, tmux: await paneInfo($), since, seq, cacheTtl: lastCache?.ttl ?? await cacheTtl($), ...(lastCache ? { cache: lastCache } : {}), bashTimeout: Number(await $.env.get('BASH_DEFAULT_TIMEOUT_MS')) || 120_000,
    ...(usage ? { startedAt: usage.startedAt, context: usage.context, ...(usage.cost ? { cost: usage.cost.usd } : {}) } : {}),
    ...(version ? { version } : {}), ...(model ? { model } : {}), ...(address ? { address } : {}),
  }, now)
  const reason = state === 'blocked' ? Object.values(rec.blocked)[0]?.reason : state === 'person' ? L.waits?.reason : undefined
  published = { state, since, seq, ...(reason === undefined ? {} : { toast: reason }) }
  await $.state.set(LANES, L)
  await $.state.set(PUBLISHED, published)
  // One spawn: put the record, then read comb's reading of the cache (claude-comb's `claude.cache`, for this session). That
  // reading drives this heartbeat's decisions and goes into the next record. `null` (none yet), no
  // answer or a failed put print nothing usable: no reading, so the estimate.
  const put = await run($, ['comb', 'io', '--global', '--ttl', TTL, key(session), 'claude.cache', '-f', 'json'], { stdin: JSON.stringify(rec), env: { CLAUDE_CODE_SESSION_ID: session } })
  const cache = ok(put) ? parseCache(put!.stdout) : undefined
  lastCache = cache
  // A failed put (exit 2: daemon unreachable, or it refused the data) still rings below; the next heartbeat retries.
  if (!ok(put)) $.ui.log(`pulse: comb io failed: ${put?.stderr.trim() ?? 'did not run'}`, { to: 'debug' })
  if (rings) await ringBell($).catch(() => {})
  if (reason !== toasted) await setToast($, reason)
  const decision = decide(L, state, cache?.ttl ?? rec.cacheTtl, now, usage?.context.tokens ?? 0, await parked($), cache)
  if (decision) {
    await $.state.set(LANES, L)
    void logPolicy($, { kind: 'decide', decision, state, context: usage?.context.tokens ?? 0, lastRequest: L.lastRequest }).catch(() => {})
    if (decision === 'handover' && await $.env.get('PULSE_HANDOVER') !== '0') {
      L.handover = 'asked'
      await $.state.set(LANES, L)
      void $.prompt.submit({ text: HANDOVER }).catch(() => {})
    }
  }
  if (keepaliveDue(L, state, cache?.ttl ?? rec.cacheTtl, now, cache) && await $.env.get('PULSE_KEEPALIVE') !== '0' && !await parked($)) {
    keepaliveSent(L, now)
    await $.state.set(LANES, L)
    void $.prompt.submit({ text: KEEPALIVE }).catch(() => {})
  }
}

// When each subagent's transcript was last written, by agent id: `<transcript>/subagents/agent-<id>.jsonl`.
// shortcut: the folder layout is the engine's convention, not an API; read progress from the engine
// once its agent list reports a background subagent's requests.
async function subagentWrites($: EngineInterface): Promise<Record<string, number>> {
  const t = await $.session.info().then(i => i.transcriptPath, () => undefined)
  if (!t) return {}
  const out: Record<string, number> = {}
  for (const e of await $.fs.list(`${t.replace(/\.jsonl$/, '')}/subagents`).catch(() => [])) {
    const m = /^agent-(.+)\.jsonl$/.exec(e.name)
    if (m && e.kind === 'file') out[m[1]!] = Math.floor(e.mtimeMs) // the sidebar reads whole milliseconds
  }
  return out
}

// When each background task's output file was last written, by task id: `<session>/tasks/<id>.output`,
// beside the scratchpad. shortcut: the engine's folder convention, not an API, like subagentWrites.
async function shellWrites($: EngineInterface): Promise<Record<string, number>> {
  const pad = await $.session.info().then(i => i.scratchpadDir, () => undefined)
  if (!pad) return {}
  const out: Record<string, number> = {}
  for (const e of await $.fs.list(`${pad.replace(/\/[^/]+\/?$/, '')}/tasks`).catch(() => [])) {
    const m = /^(.+)\.output$/.exec(e.name)
    if (m && e.kind === 'file') out[m[1]!] = Math.floor(e.mtimeMs)
  }
  return out
}

// The name other agents send to (SendMessage `to`), from Claude Code's session registry: set by /rename
// or --name, else derived from the folder. The registry file is found by this session's id and then
// re-read each heartbeat, so a /rename shows. shortcut: the registry's format is undocumented; read
// the engine's own once it exposes the session's name.
let registryFile: string | undefined

async function ownAddress($: EngineInterface): Promise<string | undefined> {
  const id = await $.session.id()
  const read = async (path: string) => {
    const text = await $.fs.read(path).catch(() => undefined)
    try {
      const v = text ? JSON.parse(text) as { name?: unknown; sessionId?: unknown } : undefined
      return v?.sessionId === id && typeof v.name === 'string' ? v.name : undefined
    } catch { return undefined }
  }
  if (registryFile) {
    const name = await read(registryFile)
    if (name) return name
  }
  const dir = `${await $.env.get('CLAUDE_CONFIG_DIR') || `${await $.env.get('HOME')}/.claude`}/sessions`
  for (const e of await $.fs.list(dir).catch(() => [])) {
    if (e.kind !== 'file' || !e.name.endsWith('.json')) continue
    const name = await read(`${dir}/${e.name}`)
    if (name) { registryFile = `${dir}/${e.name}`; return name }
  }
  registryFile = undefined
  return undefined
}

const KEEPALIVE = 'pulse keepalive: your prompt cache is about to expire while you wait on your own background work. ' +
  'Check each running shell, monitor and subagent and say in one line each whether it is still progressing, ' +
  'hung, or waiting on the person (a prompt or confirmation). Start nothing new and stop nothing.'

const HANDOVER = 'pulse handover: this session has been idle nearly an hour and its prompt cache is about to expire. ' +
  'In case the person comes back later, they may continue in a fresh session that has none of your context. ' +
  'Write the handover it will start from: the goal; what is done; decisions made and why; what is in progress or ' +
  'waiting, and on whom; the exact next step; the files, branches, worktrees and commands that matter. ' +
  'Reply with the handover only, in markdown. Start nothing new, stop nothing, and change no files.'

// Mutate the lanes, then publish without waiting (the queue keeps order); a new blocker also
// republishes once its debounce has passed.
async function change($: EngineInterface, fn: (now: number) => void) {
  await loadOnce($)
  const now = await $.clock.now()
  const before = Object.keys(L.blocked).length
  fn(now)
  if (Object.keys(L.blocked).length > before) $.clock.after(DEBOUNCE + 50, () => void publish($))
  void publish($)
}

const agentOf = (e: { agentId?: string }) => e.agentId ?? MAIN
const classicAgent = (e: { agent_id?: string }) => e.agent_id ?? MAIN

export const RING_TOOL = {
  name: 'ring',
  description:
    'Get the person\'s attention urgently: marks this session blocked (red ! in tmux), rings the bell and posts a desktop ' +
    'notification until their next prompt. Only for time-sensitive needs (a code that expires, a decision blocking work now).',
  inputSchema: {
    type: 'object',
    properties: { reason: { type: 'string', description: 'What you need, in a few words.' } },
    required: ['reason'],
  },
  isDeferred: false,
}

export const SUBAGENT_REFUSAL =
  'refused: a subagent cannot alert the person. Report what you need in your result to the agent that started you, and do not wait on the person.'

export const WAIT_TOOL = {
  name: 'wait',
  description:
    'Tell the person you cannot go on without them. Call it whenever you are about to end your turn needing them to act ' +
    'or decide: approve a trust, run a UAT, sign in, answer a question, review before you merge. Pulse then shows ' +
    '"waits on you" with your reason, rings once, and stops keeping your cache warm, until their next prompt. ' +
    'Not for finishing normally, and not for work you are waiting on yourself. For something urgent, use ring.',
  inputSchema: {
    type: 'object',
    properties: { reason: { type: 'string', description: 'What they need to do, in a few words: "trust ~/ws/infra/.shuhi.sh".' } },
    required: ['reason'],
  },
  isDeferred: false,
}

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    const r = await next(e)
    await loadOnce($)
    unattended = !e.isInteractive
    await $.state.set(UNATTENDED, unattended)
    if (unattended) return r
    generation = ((await $.state.get(GENERATION)).value ?? 0) + 1
    await $.state.set(GENERATION, generation)
    await $.tool.register(RING_TOOL)
    await $.tool.register(WAIT_TOOL)
    heartbeat?.cancel()
    heartbeat = $.clock.every(HEARTBEAT, () => void publish($))
    void publish($)
    void writeTmuxConf($).catch(err => $.ui.log(`pulse: pulse.tmux not written: ${err}`, { to: 'debug' }))
    return r
  }).catch(($, e, next) => next(e))

  on('turn.start', async ($, e, next) => {
    if (!e.agentId) branch = undefined // look the branch up again once per main turn
    await change($, () => {
      turnStart(L, agentOf(e), e.turnId)
      if (!e.agentId) { delete L.judging; delete L.mayNeed } // the session moved on: an older judgment is stale
      if (!e.agentId) ownTurn = /pulse (keepalive|handover):/.test(e.text ?? '')
    })
    return next(e)
  }).catch(($, e, next) => next(e))

  on('turn.step', async function* ($, e, next) {
    if (!e.agentId) step(L, MAIN, await $.clock.now()) // the heartbeat publishes it: no put per request
    return yield* next(e)
  }).catch(async function* ($, e, next) { return yield* next(e) })

  on('turn.complete', async ($, e, next) => {
    await change($, () => turnEnd(L, agentOf(e), e.turnId))
    if (!e.agentId && L.handover === 'asked') {
      if (e.reason === 'answer' && e.answer.trim()) await saveHandover($, e.answer).catch(() => {})
      return next(e) // pulse's own turn: nothing to judge
    }
    // a declared wait needs no judging
    const ask = !e.agentId && e.reason === 'answer' && !L.waits && !ownTurn ? wouldAsk(e.answer) : undefined
    if (ask) {
      L.judging = e.turnId
      void judge($, ask, e.turnId).catch(() => {})
    }
    return next(e)
  }).catch(($, e, next) => next(e))

  // shortcut: only the main conversation's blocking compactions; a precompute runs ahead unseen, and a
  // subagent's compaction counts as that agent working. Show them too if they turn out to matter.
  on('session.compact', async ($, e, next) => {
    if (e.agentId || e.trigger === 'precompute') return next(e)
    void logPolicy($, { kind: 'compact', trigger: e.trigger, lastRequest: L.lastRequest }).catch(() => {})
    await change($, now => { L.compacting = now })
    try {
      return await next(e)
    } finally {
      await change($, () => { delete L.compacting })
    }
  }).catch(($, e, next) => next(e))

  // Subagents inherit every session tool, but only the main thread speaks for
  // the session: a subagent's need goes through its coordinator, never a bell.
  on('tool.call', { tool: /^mcp__pulse__(ring|wait)$/ }, async ($, e, next) =>
    agentOf(e) === MAIN ? next(e) : { result: SUBAGENT_REFUSAL })

  on('tool.call', { tool: /^mcp__pulse__ring$/ }, async ($, e) => {
    await change($, now => ring(L, String((e as { reason?: unknown }).reason ?? 'urgent'), now))
    return { result: 'rung: this session shows blocked until the person\'s next prompt' }
  }).catch(() => ({ result: 'ring failed: the person was not alerted' }))

  on('tool.call', { tool: /^mcp__pulse__wait$/ }, async ($, e) => {
    await change($, now => waitOn(L, String((e as { reason?: unknown }).reason ?? 'needs you'), now))
    return { result: 'noted: once this turn ends, pulse shows this session waiting on the person until their next prompt' }
  }).catch(() => ({ result: 'wait failed: pulse does not show this session waiting' }))

  on('tool.call', async ($, e, next) => {
    const id = e.tool_use_id ?? `call:${await $.clock.now()}:${counter++}`
    const { tool, tool_use_id: _id, agentId: _a, consent: _c, ...input } = e as typeof e & { consent?: string }
    await change($, now => callStart(L, id, agentOf(e), String(tool), input, now))
    let result: unknown
    try {
      const r = await next(e)
      result = 'result' in r ? r.result : undefined
      return r
    } finally {
      await change($, now => callEnd(L, id, result, now))
    }
  }).catch(($, e, next) => next(e))

  // A hook beneath may answer it (a decision or a block): then nobody is asked, so take the cause back.
  on('classic.PermissionRequest', async ($, e, next) => {
    let id: string | undefined
    await change($, now => { id = permissionAsked(L, classicAgent(e), e.tool_name, e.tool_input, now) })
    const r = await next(e)
    if (id && (r.decision || r.block)) await change($, () => { delete L.blocked[id!] })
    return r
  }).catch(($, e, next) => next(e))

  on('classic.PermissionDenied', async ($, e, next) => {
    await change($, () => permissionDenied(L, e.tool_use_id))
    return next(e)
  }).catch(($, e, next) => next(e))

  // Its result type carries no accept/decline, only `block`; an auto-accept clears at ElicitationResult.
  on('classic.Elicitation', async ($, e, next) => {
    let id = ''
    await change($, now => { id = elicitation(L, classicAgent(e), e.mcp_server_name, e.elicitation_id, now) })
    const r = await next(e)
    if (r.block) await change($, () => { delete L.blocked[id] })
    return r
  }).catch(($, e, next) => next(e))

  on('classic.ElicitationResult', async ($, e, next) => {
    await change($, () => elicitationDone(L, e.mcp_server_name, e.elicitation_id))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('classic.StopFailure', async ($, e, next) => {
    await change($, () => failure(L, String(e.error ?? '')))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('classic.SubagentStart', async ($, e, next) => {
    await change($, now => subagentStart(L, e.agent_id, e.agent_type, now))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('classic.SubagentStop', async ($, e, next) => {
    await change($, () => subagentStop(L, e.agent_id))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('classic.TaskCreated', async ($, e, next) => {
    await change($, () => task(L, false))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('classic.TaskCompleted', async ($, e, next) => {
    await change($, () => task(L, true))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('classic.Stop', async ($, e, next) => {
    await change($, now => stop(L, e.background_tasks ?? [], e.session_crons ?? [], now))
    return next(e)
  }).catch(($, e, next) => next(e))

  on('prompt.submit', async ($, e, next) => {
    if (e.origin.kind === 'composer' || e.origin.kind === 'bridge') {
      let hung: string[] = []
      if (L.policyAt) void logPolicy($, { kind: 'prompted', lastRequest: L.lastRequest }).catch(() => {}) // the outcome of its last decision
      await change($, now => {
        hung = hungWork(L, now)
        personPrompted(L)
        if (!L.title) L.title = e.text.trim().replace(/\s+/g, ' ').slice(0, 80)
      })
      // An agent asked what is running tends to say nothing; this is what pulse sees still open.
      if (hung.length) return next({ ...e, context: [...(e.context ?? []), `pulse: background work with no output for over an hour, likely hung or forgotten:\n- ${hung.join('\n- ')}`] })
    }
    return next(e)
  }).catch(($, e, next) => next(e))

  on('session.end', async ($, e, next) => {
    ended.add(e.sessionId)
    // After /clear or a resume the process goes on under a new id; otherwise nothing is left to publish.
    if (e.reason !== 'clear' && e.reason !== 'resume') { heartbeat?.cancel(); heartbeat = undefined }
    // Ended on purpose (/exit, /clear, a resume, logout), not by a signal: the sidebar forgets it
    // rather than offering it back like a crashed one.
    if (e.reason !== 'other') await markExited($, e.sessionId).catch(() => {})
    await running
    await run($, ['comb', 'put', '--global', key(e.sessionId), 'null']) // removes the node and everything under it
    L = empty()
    published = undefined
    tty = undefined
    await $.state.set(LANES, L)
    await $.state.set(PUBLISHED, null)
    return next(e)
  }).catch(($, e, next) => next(e))
}

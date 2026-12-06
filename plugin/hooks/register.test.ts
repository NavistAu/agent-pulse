import type { On } from 'claude-code'
import { expect, mock, test } from 'claude-code/testing'

import { tmuxConf } from './register'

// The engine side, stood in for: a tmux pane, a clock, comb, the toast queue, and a tool that
// answers when the test says (`hold`).
function stubEngine(on: On, env: Record<string, string> = {}, now = 1000) {
  const runs: string[][] = []
  const ioEnvs: (Record<string, string> | undefined)[] = [] // the env of each comb io
  const timeouts: [string, number | undefined][] = []
  const ioInputs: string[] = [] // the record on stdin of each comb io
  const files: Record<string, string> = {}
  const writes: string[] = []
  const clock = mock.clock(on, { now })
  mock.env(on, { TMUX_PANE: '%3', TMUX: '/tmp/tmux-501/default,99,0', HOME: '/h', PULSE_TOAST_DIR: '/tmp/pulse-toast', ...env })
  let held: Promise<void> | undefined
  const s = {
    session: 's1',
    permission: {} as Record<string, unknown>, // what the hooks beneath answer a PermissionRequest
    elicit: {} as Record<string, unknown>,
    comb: undefined as (() => Promise<void>) | undefined, // runs before each comb call; may hold or throw
    prompt_cache: undefined as string | undefined, // what comb prints for the session's statusline prompt_cache; none: nothing
    paneOptions: '|',// the pane's "@pulse_idle|@precollapse_h"
    mtimes: {} as Record<string, number>, // fs.list mtimeMs by path
    context: undefined as readonly string[] | undefined, // what the last prompt carried to the model
    prompts: [] as string[], // every prompt submitted, the mod's own included
  }
  on('session.id', () => ({ value: s.session }))
  on('session.cwd', () => ({ value: '/w' }))
  on('session.start', (_$, e) => ({ cwd: e.cwd }))
  on('turn.start', (_$, e) => ({ turnId: e.turnId }))
  on('turn.complete', () => ({ text: '' }))
  on('prompt.submit', (_$, e) => { s.context = e.context; s.prompts.push(e.text); return { text: e.text } })
  on('session.info', () => ({ value: { transcriptPath: '/t/s1.jsonl', scratchpadDir: '/tmp/c/p/s1/scratchpad' } }) as never)
  on('session.end', (_$, e) => ({ sessionId: e.sessionId }))
  on('classic.Stop', () => ({}))
  on('classic.PermissionRequest', () => s.permission)
  on('classic.Elicitation', () => s.elicit)
  on('classic.ElicitationResult', () => ({}))
  on('tool.register', () => ({ value: { tool: 'mcp__pulse__ring' } }))
  on('tool.call', async () => { await held; return { result: {} } })
  on('session.compact', async () => { await held; return { messages: [{ role: 'user', text: 'summary', toolUses: [] }] } as never })
  on('fs.write', ($, e) => { files[e.path] = e.text; writes.push(e.path); return { value: undefined } })
  on('fs.read', ($, e) => e.path in files ? { value: files[e.path]! } : { deny: 'missing' })
  on('fs.list', ($, e) => ({ value: Object.keys(files).filter(p => p.startsWith(e.path + '/')).map(p => ({ name: p.slice(e.path!.length + 1), kind: 'file' as const, size: 1, mtimeMs: s.mtimes[p] ?? 0, isLink: false })) }))
  on('process.run', async ($, e) => {
    runs.push([...e.argv])
    timeouts.push([e.argv[0]!, e.init?.timeoutMs])
    if (e.argv[1] === 'io') { ioInputs.push(e.init?.stdin ?? ''); ioEnvs.push(e.init?.env) }
    if (e.argv[0] === 'comb' && s.comb) await s.comb()
    const stdout = e.argv.includes('#{@pulse_idle}|#{@precollapse_h}') ? s.paneOptions + '\n'
      : e.argv[0] === 'comb' && e.argv[1] === 'io' ? s.prompt_cache ?? ''
      : e.argv[0] === 'tmux' ? '/dev/ttys009\n' : e.argv[0] === 'git' ? 'main\n' : ''
    return { value: { exitCode: 0, stdout, stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  const puts = () => runs.filter(a => a[0] === 'comb' && a[1] === 'io')
  const last = () => JSON.parse(ioInputs.at(-1)!)
  const hold = () => { let release!: () => void; held = new Promise(r => { release = r }); return release }
  // Hooks publish without waiting; a look first lets the queue run.
  const look = async () => { await clock.settle(); return last() }
  return Object.assign(s, { runs, ioEnvs, timeouts, files, writes, puts, last, look, clock, hold })
}

const turn = (turnId: string) => ({ text: 'go', turnId })
const done = (turnId: string, reason: 'answer' | 'aborted' = 'answer') =>
  ({ answer: '', durationMs: 1, isAborted: reason === 'aborted', turnId, reason })
const toasts = (files: Record<string, string>) =>
  Object.entries(files).filter(([p]) => p.startsWith('/tmp/pulse-toast/pulse-3-')).map(([, t]) => t)

test('a -p run or the SDK publishes nothing and rings nothing, though it sits in an agent\'s pane', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: null, isInteractive: false })
  await $.turn.start(turn('t1'))
  await $.classic.Stop({ stop_hook_active: false, background_tasks: [], session_crons: [] })
  await $.turn.complete(done('t1'))
  await s.clock.advance(20_000) // no heartbeat either
  expect(s.puts().length).toBe(0)
  expect('/dev/ttys009' in s.files).toBe(false)
  expect(toasts(s.files).length).toBe(0)
})

test('a plain answer ends awaiting and rings the normal bell', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.prompt.submit({ text: 'hi', wait: false, origin: { kind: 'composer' } })
  await $.turn.start(turn('t1'))
  expect((await s.look()).state).toBe('working')
  await $.classic.Stop({ stop_hook_active: false, background_tasks: [], session_crons: [] })
  await $.turn.complete(done('t1'))
  expect((await s.look())).toMatchObject({ state: 'awaiting', session: 's1', title: 'hi', tmux: { socket: '/tmp/tmux-501/default', pane: '%3' } })
  expect(s.puts().at(-1)).toEqual(['comb', 'io', '--global', '--ttl', '15s', 'pulse.sessions.s1', 'claude.cache', '-f', 'json'])
  expect(s.ioEnvs.at(-1)).toEqual({ CLAUDE_CODE_SESSION_ID: 's1' })
  expect(s.files['/dev/ttys009']).toBe('\x07')
  expect(s.last().rang).toEqual({ at: expect.any(Number), critical: false }) // the record that rang says so
})

for (const [how, options] of [['parked', '1|'], ['collapsed', '|42']] as const) {
  test(`a ${how} pane finishing stays silent, but still rings critical when it blocks`, async ($, on) => {
    const s = stubEngine(on)
    s.paneOptions = options
    await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
    await $.turn.start(turn('t1'))
    await $.classic.Stop({ stop_hook_active: false, background_tasks: [], session_crons: [] })
    await $.turn.complete(done('t1'))
    expect((await s.look()).state).toBe('awaiting')
    expect(s.files['/dev/ttys009']).toBeUndefined()
    await $.tool.call({ tool: 'mcp__pulse__ring', reason: 'need you' })
    expect((await s.look()).state).toBe('blocked')
    expect(s.files['/dev/ttys009']).toBe('\x07')
  })
}

test('a turn that leaves a background shell is silent', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.turn.start(turn('t1'))
  await $.classic.Stop({ stop_hook_active: false, background_tasks: [{ id: 'b1', type: 'shell', status: 'running', description: 'dev' }], session_crons: [] })
  await $.turn.complete(done('t1'))
  expect((await s.look()).state).toBe('background')
  expect(s.files['/dev/ttys009']).toBeUndefined()
})

test('a permission prompt left unanswered past the debounce rings critical and toasts', async ($, on) => {
  const s = stubEngine(on)
  const release = s.hold()
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.turn.start(turn('t1'))
  const call = $.tool.call({ tool: 'Bash', command: 'rm x' })
  await s.clock.settle()
  await $.classic.PermissionRequest({ tool_name: 'Bash', tool_input: { command: 'rm x' } })
  expect((await s.look()).state).toBe('working') // still inside the debounce
  expect(toasts(s.files)).toEqual([])
  await s.clock.advance(1100)
  expect((await s.look()).state).toBe('blocked')
  expect(s.files['/dev/ttys009']).toBe('\x07')
  expect(toasts(s.files)[0]).toContain('permission: Bash')
  release()
  await call
  expect((await s.look()).state).toBe('working')
  expect(toasts(s.files)).toContain('\n--remove\n--group\npulse-3\n')
})

test('a permission prompt answered within the debounce stays silent', async ($, on) => {
  const s = stubEngine(on)
  const release = s.hold()
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.turn.start(turn('t1'))
  const call = $.tool.call({ tool: 'Bash', command: 'rm x' })
  await s.clock.settle()
  await $.classic.PermissionRequest({ tool_name: 'Bash', tool_input: { command: 'rm x' } })
  release()
  await call
  await s.clock.advance(1100)
  expect((await s.look()).state).toBe('working')
  expect(toasts(s.files)).toEqual([])
  expect(s.files['/dev/ttys009']).toBeUndefined()
})

test('an aborted turn with no Stop is unsure and silent', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.turn.start(turn('t1'))
  await $.turn.complete(done('t1', 'aborted'))
  expect((await s.look()).state).toBe('unsure')
  expect(s.files['/dev/ttys009']).toBeUndefined()
})

test('a prompt from neither the composer nor the bridge leaves a ring standing', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.tool.call({ tool: 'mcp__pulse__ring', reason: 'code expires' } as never)
  expect((await s.look()).state).toBe('blocked')
  await $.prompt.submit({ text: 'tick', origin: { kind: 'task-notification' } } as never)
  expect((await s.look()).state).toBe('blocked')
  await $.prompt.submit({ text: 'ok', wait: false, origin: { kind: 'composer' } })
  expect((await s.look()).state).toBe('awaiting')
})

test('/clear deletes the old node', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.session.end({ reason: 'clear', sessionId: 's1', resume: { id: 's1' } })
  expect(s.runs).toContainEqual(['comb', 'put', '--global', 'pulse.sessions.s1', 'null'])
})

test('lanes survive a reload through $.state', async ($, on) => {
  const s = stubEngine(on)
  on('state.get', (_$, e, next) => e.key === 'lanes'
    ? { value: { value: { ...emptyLanes, background: [{ id: 'b1', type: 'shell', status: 'running', description: 'd', firstSeen: 5 }] }, version: 1 } }
    : e.key === 'published' ? { value: { value: { state: 'background', since: 5, seq: 3 }, version: 1 } } : next(e))
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  expect((await s.look())).toMatchObject({ state: 'background', since: 5, seq: 4 })
  expect(s.files['/dev/ttys009']).toBeUndefined()
})

const start = ($: { session: { start: (e: { cwd: string; surface: 'terminal'; isInteractive: boolean }) => Promise<unknown> } }) =>
  $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
const stopEmpty = { stop_hook_active: false, background_tasks: [], session_crons: [] }
const reasons = (r: { blocked: Record<string, { reason: string }> }) => Object.values(r.blocked).map(c => c.reason)

test('a task-notification turn ending with nothing pending is awaiting and rings', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.prompt.submit({ text: 'bg done', origin: { kind: 'task-notification' } } as never)
  await $.turn.start(turn('t1'))
  expect((await s.look()).state).toBe('working')
  await $.classic.Stop(stopEmpty)
  await $.turn.complete(done('t1'))
  expect((await s.look()).state).toBe('awaiting')
  expect(s.files['/dev/ttys009']).toBe('\x07')
})

test('a permission another hook answers never blocks', async ($, on) => {
  const s = stubEngine(on)
  s.permission = { decision: { behavior: 'allow' } }
  const release = s.hold()
  await start($)
  await $.turn.start(turn('t1'))
  const call = $.tool.call({ tool: 'Bash', command: 'sleep 9' })
  await s.clock.settle()
  await $.classic.PermissionRequest({ tool_name: 'Bash', tool_input: { command: 'sleep 9' } })
  await s.clock.advance(5000)
  expect((await s.look()).state).toBe('working')
  expect(toasts(s.files)).toEqual([])
  expect(s.files['/dev/ttys009']).toBeUndefined()
  release()
  await call
})

test('an elicitation is debounced, and one another hook blocks never shows', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.turn.start(turn('t1'))
  s.elicit = { block: 'declined' }
  await $.classic.Elicitation({ mcp_server_name: 'srv', message: 'k?', elicitation_id: 'e1' } as never)
  await s.clock.advance(1100)
  expect((await s.look()).state).toBe('working')
  s.elicit = {}
  await $.classic.Elicitation({ mcp_server_name: 'srv', message: 'k?', elicitation_id: 'e2' } as never)
  expect((await s.look()).state).toBe('working')
  await s.clock.advance(1100)
  expect((await s.look()).state).toBe('blocked')
})

test('a question that also raises a PermissionRequest is one cause, cleared when answered', async ($, on) => {
  const s = stubEngine(on)
  const release = s.hold()
  await start($)
  await $.turn.start(turn('t1'))
  const call = $.tool.call({ tool: 'AskUserQuestion', questions: [] } as never)
  await s.clock.settle()
  await $.classic.PermissionRequest({ tool_name: 'AskUserQuestion', tool_input: { questions: [] } })
  await s.clock.advance(1100)
  expect(reasons(await s.look())).toEqual(['question'])
  release()
  await call
  await $.classic.Stop(stopEmpty)
  await $.turn.complete(done('t1'))
  expect(await s.look()).toMatchObject({ state: 'awaiting', blocked: {} })
})

test('a subagent turn end clears its causes even when its turn start went unheard', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.turn.start(turn('t1'))
  await $.classic.PermissionRequest({ tool_name: 'Bash', tool_input: { command: 'x' }, agent_id: 'a1' } as never)
  await s.clock.advance(1100)
  expect((await s.look()).state).toBe('blocked')
  await $.turn.complete({ ...done('s1'), agentId: 'a1' } as never)
  expect((await s.look()).state).toBe('working')
})

test('a comb that fails still rings and toasts', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.turn.start(turn('t1'))
  s.comb = () => Promise.reject(new Error('comb: not found'))
  await $.tool.call({ tool: 'mcp__pulse__ring', reason: 'code expires' } as never)
  await s.clock.settle()
  expect(s.files['/dev/ttys009']).toBe('\x07')
  expect(toasts(s.files)[0]).toContain('code expires')
})

test('comb and pane lookups carry a short timeout', async ($, on) => {
  const s = stubEngine(on)
  await $.tool.call({ tool: 'mcp__pulse__ring', reason: 'now' } as never)
  await s.clock.settle()
  const argv0 = (n: string) => s.timeouts.filter(([a]) => a === n).map(([, t]) => t)
  expect(argv0('comb').length).toBeGreaterThan(0)
  expect([...new Set([...argv0('comb'), ...argv0('tmux')])]).toEqual([3000])
})

test('hooks do not wait for the comb put', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await s.clock.settle()
  let free!: () => void
  s.comb = () => new Promise(r => { free = r })
  await $.turn.start(turn('t1')) // hangs here if the hook awaited the held put
  await s.clock.settle()
  s.comb = undefined
  free()
  expect((await s.look()).state).toBe('working')
})

test('a changed cause while blocked re-toasts with the remaining reason', async ($, on) => {
  const s = stubEngine(on)
  const release = s.hold()
  await start($)
  await $.turn.start(turn('t1'))
  await $.tool.call({ tool: 'mcp__pulse__ring', reason: 'code expires' } as never)
  const call = $.tool.call({ tool: 'Bash', command: 'rm x' })
  await s.clock.settle()
  await $.classic.PermissionRequest({ tool_name: 'Bash', tool_input: { command: 'rm x' } })
  await s.clock.advance(1100)
  expect(toasts(s.files).length).toBe(1)
  await $.prompt.submit({ text: 'ok', wait: false, origin: { kind: 'composer' } })
  expect((await s.look()).state).toBe('blocked')
  expect(toasts(s.files).at(-1)).toContain('permission: Bash')
  release()
  await call
  await s.clock.settle()
  expect(toasts(s.files).at(-1)).toContain('--remove')
})

test('/clear: nothing rewrites the old node, and the next publish uses the new id', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.session.end({ reason: 'clear', sessionId: 's1', resume: { id: 's1' } })
  const n = s.puts().length
  await s.clock.advance(5000) // a heartbeat while the id still reads the old one
  expect(s.puts().length).toBe(n)
  s.session = 's2'
  await $.turn.start(turn('t1'))
  await s.clock.settle()
  expect(s.puts().at(-1)![5]).toBe('pulse.sessions.s2')
})

test('an exit stops the heartbeat', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.session.end({ reason: 'prompt_input_exit', sessionId: 's1', resume: { id: 's1' } })
  s.session = 's2'
  const n = s.puts().length
  await s.clock.advance(20_000)
  expect(s.puts().length).toBe(n)
})

test('an exit on purpose marks the session for the sidebar to forget; a signal does not', async ($, on) => {
  const s = stubEngine(on)
  await start($)
  await $.session.end({ reason: 'prompt_input_exit', sessionId: 's1', resume: { id: 's1' } })
  expect(s.files['/h/.local/state/pulse/exited/s1']).toBe('')
  await $.session.end({ reason: 'other', sessionId: 's2', resume: { id: 's2' } })
  expect('/h/.local/state/pulse/exited/s2' in s.files).toBe(false)
})

test('saved lanes load before any hook publishes, and a pending blocker is re-armed', async ($, on) => {
  const s = stubEngine(on)
  on('state.get', (_$, e) => e.key === 'lanes'
    ? { value: { value: { ...emptyLanes, main: true, blocked: { u1: { reason: 'question', agent: 'main', turn: 't1', visibleAt: 1500 } } }, version: 1 } }
    : { value: { value: { state: 'working', since: 5, seq: 3 }, version: 1 } })
  await $.classic.Stop(stopEmpty) // a reload: no session.start comes first
  expect(await s.look()).toMatchObject({ state: 'working', since: 5, seq: 4 })
  await s.clock.advance(600)
  expect((await s.look()).state).toBe('blocked')
})

const emptyLanes = {
  main: false, turns: {}, stopped: false, calls: {}, fg: {}, agents: {},
  background: [], crons: [], uncertain: false, blocked: {}, lastRequest: 0, title: '',
}

test('a big idle session is asked for a handover once as its cache expires; its answer is saved for a fresh start', async ($, on) => {
  const s = stubEngine(on)
  on('session.usage', () => ({ value: { startedAt: 0, context: { tokens: 200_000, window: 1_000_000 } } }) as never)
  const store = new Map<string, unknown>([['lanes', { ...emptyLanes, lastRequest: 1000 }]]) // its last request just now
  on('state.get', (_$, e) => ({ value: { value: store.get(e.key), version: 1 } }) as never)
  on('state.set', (_$, e) => { store.set(e.key, e.value); return { value: { version: 1 } } as never })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await s.clock.advance(200_000) // the 5-min cache still has over a minute left
  expect(s.prompts.filter(p => p.startsWith('pulse handover'))).toHaveLength(0)
  await s.clock.advance(60_000)
  expect(s.prompts.filter(p => p.startsWith('pulse handover'))).toHaveLength(1)
  await $.turn.start(turn('h'))
  await $.turn.complete({ ...done('h'), answer: '## Goal\nship it' })
  await s.clock.settle()
  expect(s.files['/h/.local/state/pulse/handover/s1.md']).toContain('## Goal\nship it')
  expect(s.files['/h/.local/state/pulse/handover/s1.md']).toContain('claude --resume s1')
  expect(s.files['/h/.local/state/pulse/judge/s1.jsonl']).toBeUndefined() // pulse's own turn is not judged
  expect((await s.look()).handover).toBe(true)
  await s.clock.advance(300_000) // the next expiry: already handed over, so it goes cold
  expect(s.prompts.filter(p => p.startsWith('pulse handover'))).toHaveLength(1)
  await $.prompt.submit({ text: 'back', wait: false, origin: { kind: 'composer' } })
  expect((await s.look()).handover).toBe(false)
})

const CONF = '/h/.local/state/pulse/pulse.tmux'

// The test's own $ has no plugin root; the mod's does, so read it back from what was written.
const rootIn = (conf: string | undefined) => conf?.match(/%hidden PULSE="(\S+)\/bin\/pulse"/)?.[1]

test('session.start writes pulse.tmux with the binary path', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await s.clock.settle()
  const root = rootIn(s.files[CONF])
  expect(root).toMatch(/\/plugin$/)
  expect(s.files[CONF]).toBe(tmuxConf(root!))
  expect(s.files[CONF]).toContain('C-p display-popup -E -w 90% -h 70% "$PULSE tui --popup"')
  expect(s.files[CONF]).toContain('-n C-M-s run -b "$PULSE sidebar"')
  expect(s.files[CONF]).toContain("set-hook -g after-new-window[71] \"run -b '$PULSE colours'\"")
})

test('session.start leaves an unchanged pulse.tmux alone', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await s.clock.settle()
  expect(s.writes.filter(p => p === CONF).length).toBe(1)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true }) // a reload
  await s.clock.settle()
  expect(s.writes.filter(p => p === CONF).length).toBe(1)
})

test('a compaction shows the session working and compacting until it is done', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.classic.Stop({ stop_hook_active: false, background_tasks: [], session_crons: [] })
  expect((await s.look()).state).toBe('awaiting')
  const release = s.hold()
  const compact = $.session.compact({ trigger: 'manual', messages: [{ role: 'user', text: 'hi', toolUses: [] }] } as never)
  expect(await s.look()).toMatchObject({ state: 'working', compacting: 1000 })
  release()
  await compact
  expect(await s.look()).toMatchObject({ state: 'awaiting', compacting: 0 })
})

test('the normal bell rings once per prompt: a peer reply going quiet again stays silent', async ($, on) => {
  const s = stubEngine(on)
  const stopNone = { stop_hook_active: false, background_tasks: [], session_crons: [] }
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.prompt.submit({ text: 'hi', wait: false, origin: { kind: 'composer' } })
  await $.turn.start(turn('t1'))
  await s.look()
  await $.classic.Stop(stopNone)
  await $.turn.complete(done('t1'))
  expect((await s.look()).state).toBe('awaiting')
  expect(s.writes.filter(p => p === '/dev/ttys009').length).toBe(1)
  await $.turn.start(turn('t2')) // a peer's reply, not the person
  expect((await s.look()).state).toBe('working')
  await $.classic.Stop(stopNone)
  await $.turn.complete(done('t2'))
  expect((await s.look()).state).toBe('awaiting')
  expect(s.writes.filter(p => p === '/dev/ttys009').length).toBe(1)
  await $.prompt.submit({ text: 'again', wait: false, origin: { kind: 'composer' } })
  await $.turn.start(turn('t3'))
  await s.look()
  await $.classic.Stop(stopNone)
  await $.turn.complete(done('t3'))
  await s.look()
  expect(s.writes.filter(p => p === '/dev/ttys009').length).toBe(2)
})

test('the cache lifetime follows ENABLE_PROMPT_CACHING_1H, and FORCE_PROMPT_CACHING_5M wins', async ($, on) => {
  const s = stubEngine(on, { ENABLE_PROMPT_CACHING_1H: '1' })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  expect((await s.look()).cacheTtl).toBe(3_600_000)
})

test('the record carries the name other agents message the session by, found in the registry by session id', async ($, on) => {
  const s = stubEngine(on)
  s.files['/h/.claude/sessions/77.json'] = JSON.stringify({ sessionId: 'other', name: 'not-me' })
  s.files['/h/.claude/sessions/88.json'] = JSON.stringify({ sessionId: 's1', name: 'claude-9b' })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  expect((await s.look()).address).toBe('claude-9b')
  s.files['/h/.claude/sessions/88.json'] = JSON.stringify({ sessionId: 's1', name: 'renamed' }) // a /rename
  await s.clock.advance(5000)
  expect((await s.look()).address).toBe('renamed')
})

test('a newer load of the mod stops the older one publishing', async ($, on) => {
  let newer = false // flips when a reload's newer load takes over
  on('state.get', (_$, e, next) => newer && e.key === 'generation' ? { value: { value: 99, version: 9 } } : next(e))
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await s.look()
  newer = true
  const before = s.puts().length
  await s.clock.advance(20_000)
  await s.clock.settle()
  expect(s.puts().length).toBe(before)
})

test('an agent that declares a wait shows waiting on the person after its turn, over its own background work, until they prompt', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.prompt.submit({ text: 'deploy it', wait: false, origin: { kind: 'composer' } })
  await $.turn.start(turn('t1'))
  await $.tool.call({ tool: 'mcp__pulse__wait', reason: 'trust ~/ws/infra/.shuhi.sh' } as never)
  expect((await s.look()).state).toBe('working') // the turn still runs
  await $.classic.Stop({ stop_hook_active: false, background_tasks: [{ id: 'b1', type: 'shell', status: 'running', description: 'tail' }], session_crons: [] })
  await $.turn.complete(done('t1'))
  expect(await s.look()).toMatchObject({ state: 'person', waits: 'trust ~/ws/infra/.shuhi.sh' })
  expect(s.files['/dev/ttys009']).toBe('\x07')
  expect(s.last().rang).toEqual({ at: expect.any(Number), critical: true })
  expect(toasts(s.files).at(-1)).toContain('trust ~/ws/infra/.shuhi.sh')
  await $.prompt.submit({ text: 'done', wait: false, origin: { kind: 'composer' } })
  expect(await s.look()).toMatchObject({ state: 'background', waits: '' })
})

test('the person prompting a session with an hour-silent shell tells the agent what is hung', async ($, on) => {
  const s = stubEngine(on, {}, 10 * 3_600_000)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  s.files['/tmp/c/p/s1/tasks/b1.output'] = ''
  s.mtimes['/tmp/c/p/s1/tasks/b1.output'] = 3_600_000 // written 9 hours before the clock
  await $.classic.Stop({ stop_hook_active: false, background_tasks: [{ id: 'b1', type: 'shell', status: 'running', description: 'wait', command: 'until grep -q rc= out; do sleep 30; done' }], session_crons: [] })
  await s.look()
  expect(s.last().background[0].movedAt).toBe(3_600_000)
  await $.prompt.submit({ text: 'what is running?', wait: false, origin: { kind: 'composer' } })
  expect(s.context?.at(-1)).toContain('shell b1 (until grep -q rc= out; do sleep 30; done): no output for 540 min')
  s.mtimes['/tmp/c/p/s1/tasks/b1.output'] = 10 * 3_600_000 - 1_000 // it wrote: nothing to say
  await s.clock.advance(6_000)
  await $.prompt.submit({ text: 'and now?', wait: false, origin: { kind: 'composer' } })
  expect(s.context).toBeUndefined()
})

test('a main turn end asks the judge off the turn path; a yes shows as mayNeed until the session moves on', async ($, on) => {
  const s = stubEngine(on, { PULSE_JUDGE_URL: 'http://judge.local:8089/v1/systemone' })
  const asked: { url: string; body: string }[] = []
  let answer = 0.8
  let release: (() => void) | undefined
  on('http.fetch', async (_$, e) => {
    asked.push({ url: e.url, body: e.init?.body ?? '' })
    if (release === undefined) await new Promise<void>(r => { release = r }) // the first call answers when the test says
    return { value: { status: 200, ok: true, headers: {}, text: JSON.stringify({ answers: { needs: { type: 'noul', noul: answer } } }) } }
  })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.turn.start(turn('t1'))
  await $.turn.complete({ ...done('t1'), answer: 'Deployed to 10.0.0.8. Say go and I will merge.' }) // returns before the judge answers
  await s.clock.settle()
  expect(asked[0]!.url).toBe('http://judge.local:8089/v1/systemone')
  expect(JSON.parse(asked[0]!.body).state.message).toBe('Deployed to <ip>. Say go and I will merge.')
  expect((await s.look()).mayNeed).toBe(0)
  release!()
  await s.clock.settle()
  expect((await s.look()).mayNeed).toBe(0.8)
  expect(JSON.parse(s.files['/h/.local/state/pulse/judge/s1.jsonl']!.trim())).toMatchObject({ cwd: '/w', p: 0.8 })
  await $.turn.start(turn('t2')) // the session moved on: the old yes is stale
  expect((await s.look()).mayNeed).toBe(0)
  answer = 0.2
  await $.turn.complete({ ...done('t2'), answer: 'All done, tests pass.' })
  await s.clock.settle()
  expect((await s.look()).mayNeed).toBe(0) // a no shows nothing
  // a declared wait and a subagent's turn are not judged
  await $.turn.start(turn('t3'))
  await $.tool.call({ tool: 'mcp__pulse__wait', reason: 'review' } as never)
  await $.turn.complete({ ...done('t3'), answer: 'Over to you.' })
  await $.turn.start({ text: 'go', turnId: 's', agentId: 'a1' } as never)
  await $.turn.complete({ ...done('s'), agentId: 'a1', answer: 'subagent report' } as never)
  await $.turn.start({ text: 'The pulse plugin sent a message:\npulse keepalive: check each shell', turnId: 'k' })
  await $.turn.complete({ ...done('k'), answer: 'build: still progressing' })
  await s.clock.settle()
  expect(asked).toHaveLength(2) // nor a keepalive turn pulse itself prompted
})

test('a judge answer that comes after the person prompts is dropped', async ($, on) => {
  const s = stubEngine(on)
  let release!: () => void
  on('http.fetch', async () => {
    await new Promise<void>(r => { release = r })
    return { value: { status: 200, ok: true, headers: {}, text: '{"answers":{"needs":{"type":"noul","noul":0.9}}}' } }
  })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await $.turn.start(turn('t1'))
  await $.turn.complete({ ...done('t1'), answer: 'Which option do you want?' })
  await s.clock.settle()
  await $.prompt.submit({ text: 'the first', wait: false, origin: { kind: 'composer' } })
  release()
  await s.clock.settle()
  expect((await s.look()).mayNeed).toBe(0)
})

test('a subagent cannot ring or wait on the person', async ($, on) => {
  const s = stubEngine(on)
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  for (const tool of ['mcp__pulse__ring', 'mcp__pulse__wait']) {
    const r = await $.tool.call({ tool, reason: 'awaiting deploy task completion', agentId: 'a1' } as never)
    expect(JSON.stringify(r)).toContain('cannot alert the person')
  }
  expect((await s.look()).state).not.toBe('blocked')
  await $.tool.call({ tool: 'mcp__pulse__ring', reason: 'code expires' } as never)
  expect((await s.look()).state).toBe('blocked')
})

test('the cache comes from comb: read by the heartbeat\'s one comb io, in the next record', async ($, on) => {
  const s = stubEngine(on)
  s.prompt_cache = JSON.stringify({ warm: true, ttl: '1h', expires_at: 4000 })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  expect((await s.look()).cache).toBeUndefined() // one heartbeat behind: the first record is put before the first reading
  await s.clock.advance(5000)
  const r = await s.look()
  expect(r.cache).toEqual({ expiresAt: 4_000_000, ttl: 3_600_000, warm: true })
  expect(r.cacheTtl).toBe(3_600_000)
})

test('a cold cache in comb (expires_at null) is cold in the record', async ($, on) => {
  const s = stubEngine(on)
  s.prompt_cache = JSON.stringify({ warm: false, ttl: '5m', expires_at: null })
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await s.look()
  await s.clock.advance(5000)
  expect((await s.look()).cache).toEqual({ expiresAt: null, ttl: 300_000, warm: false })
})

test('with nothing in comb the record has no cache and the lifetime is the env guess', async ($, on) => {
  const s = stubEngine(on, { ENABLE_PROMPT_CACHING_1H: '1' })
  s.prompt_cache = 'null'
  await $.session.start({ cwd: '/w', surface: 'terminal', isInteractive: true })
  await s.look()
  await s.clock.advance(5000)
  const r = await s.look()
  expect(r.cache).toBeUndefined()
  expect(r.cacheTtl).toBe(3_600_000)
})

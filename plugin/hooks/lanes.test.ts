import { expect, test } from 'claude-code/testing'

import { bell, keepaliveDue, keepaliveSent, callEnd, callStart, derive, failure, subagentStart, subagentStop, task as taskEvent, elicitation, elicitationDone, empty, MAIN, permissionAsked, permissionDenied, personPrompted, reapSubagents, record, ring, step, stop, turnEnd, turnStart } from './lanes'

test('a main turn is working, and ends unsure without a Stop', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  step(l, MAIN, 100)
  expect(derive(l, 100)).toBe('working')
  expect(l.lastRequest).toBe(100)
  turnEnd(l, MAIN, 't1')
  expect(l.main).toBe(false)
  expect(derive(l, 200)).toBe('unsure')
})

test('a subagent turn never touches main or lastRequest', () => {
  const l = empty()
  turnStart(l, 'a1', 's1')
  step(l, 'a1', 100)
  expect(l.main).toBe(false)
  expect(l.lastRequest).toBe(0)
})

test('parallel main tools each hold their own fg slot', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Bash', { command: 'sleep 9' }, 10)
  callStart(l, 'u2', MAIN, 'Read', { file_path: '/x' }, 11)
  callEnd(l, 'u2', undefined, 12)
  expect(Object.keys(l.fg)).toEqual(['u1'])
  expect(l.fg.u1).toMatchObject({ tool: 'Bash', command: 'sleep 9', startedAt: 10, turn: 't1' })
})

test('subagent tool calls are indexed but never in fg', () => {
  const l = empty()
  turnStart(l, 'a1', 's1')
  callStart(l, 'u1', 'a1', 'Bash', { command: 'ls' }, 10)
  expect(l.fg).toEqual({})
  expect(l.calls.u1).toMatchObject({ agent: 'a1', turn: 's1', tool: 'Bash' })
})

test('a foreground Agent call is an agents entry; a background one is not', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Agent', { subagent_type: 'Explore', description: 'find it' }, 10)
  callStart(l, 'u2', MAIN, 'Agent', { subagent_type: 'Explore', description: 'bg', run_in_background: true }, 10)
  expect(l.agents).toEqual({ u1: { type: 'Explore', description: 'find it', startedAt: 10, turn: 't1' } })
  expect(l.fg).toEqual({})
})

test('a Bash result that went to the background joins background at once', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Bash', { command: 'npm run dev' }, 10)
  callEnd(l, 'u1', { backgroundTaskId: 'b7' }, 20)
  expect(l.background).toEqual([
    { id: 'b7', type: 'shell', status: 'running', description: 'npm run dev', command: 'npm run dev', firstSeen: 20 },
  ])
})

test('turn end drops leftover calls of that turn only', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Bash', { command: 'x' }, 10)
  turnStart(l, 'a1', 's1')
  callStart(l, 'u2', 'a1', 'Bash', { command: 'y' }, 10)
  turnEnd(l, MAIN, 't1')
  expect(l.fg).toEqual({})
  expect(Object.keys(l.calls)).toEqual(['u2'])
})

const task = (id: string) => ({ id, type: 'shell', status: 'running', description: id })

test('Stop decides: nothing pending is awaiting; background; sleeping', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  stop(l, [], [], 50)
  turnEnd(l, MAIN, 't1')
  expect(derive(l, 60)).toBe('awaiting')

  turnStart(l, MAIN, 't2')
  stop(l, [task('b1')], [], 70)
  turnEnd(l, MAIN, 't2')
  expect(derive(l, 80)).toBe('background')

  turnStart(l, MAIN, 't3')
  stop(l, [], [{ id: 'c1', schedule: '5 17 11 11 *', recurring: false, prompt: 'go' }], 90)
  turnEnd(l, MAIN, 't3')
  expect(derive(l, 95)).toBe('sleeping')
})

test('Stop replaces background wholesale but keeps firstSeen', () => {
  const l = empty()
  stop(l, [task('b1'), task('b2')], [], 10)
  stop(l, [task('b2'), task('b3')], [], 20)
  expect(l.background.map(b => [b.id, b.firstSeen])).toEqual([['b2', 10], ['b3', 20]])
})

test('a Stop clears uncertainty', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  turnEnd(l, MAIN, 't1')
  expect(l.uncertain).toBe(true)
  stop(l, [], [], 10)
  expect(l.uncertain).toBe(false)
})

test('a question blocks only after the debounce, and only until its call settles', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'AskUserQuestion', {}, 100)
  expect(derive(l, 500)).toBe('working')
  expect(derive(l, 1100)).toBe('blocked')
  callEnd(l, 'u1', undefined, 2000)
  expect(derive(l, 2000)).toBe('working')
})

test('permission attaches to the same agent call with equal input; denial by call id clears it', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  turnStart(l, 'a1', 's1')
  callStart(l, 'u1', MAIN, 'Bash', { command: 'rm x' }, 10)
  callStart(l, 'u2', 'a1', 'Bash', { command: 'rm x' }, 11)
  permissionAsked(l, 'a1', 'Bash', { command: 'rm x' }, 20)
  expect(Object.keys(l.blocked)).toEqual(['u2'])
  expect(l.blocked.u2).toMatchObject({ reason: 'permission: Bash', agent: 'a1', turn: 's1', visibleAt: 1020 })
  permissionDenied(l, 'u2')
  expect(l.blocked).toEqual({})
})

test('permission with input rewritten by another hook falls back to the newest same-tool call', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Bash', { command: 'a' }, 10)
  callStart(l, 'u2', MAIN, 'Bash', { command: 'b' }, 11)
  permissionAsked(l, MAIN, 'Bash', { command: 'trash b' }, 20)
  expect(Object.keys(l.blocked)).toEqual(['u2'])
  callEnd(l, 'u1', undefined, 30)
  expect(Object.keys(l.blocked)).toEqual(['u2'])
})

test('a subagent turn end clears its causes and not main ones', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  turnStart(l, 'a1', 's1')
  callStart(l, 'u1', MAIN, 'AskUserQuestion', {}, 10)
  permissionAsked(l, 'a1', 'Bash', { command: 'x' }, 10)
  turnEnd(l, 'a1', 's1')
  expect(Object.keys(l.blocked)).toEqual(['u1'])
})

test('a question raising its own PermissionRequest stays one cause, cleared when answered', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'AskUserQuestion', { questions: [] }, 10)
  expect(permissionAsked(l, MAIN, 'AskUserQuestion', { questions: [] }, 11)).toBeUndefined()
  expect(Object.keys(l.blocked)).toEqual(['u1'])
  expect(l.blocked.u1!.reason).toBe('question')
  callEnd(l, 'u1', undefined, 20)
  expect(l.blocked).toEqual({})
})

test('two equal calls each get their own permission cause', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Bash', { command: 'rm x' }, 10)
  callStart(l, 'u2', MAIN, 'Bash', { command: 'rm x' }, 11)
  permissionAsked(l, MAIN, 'Bash', { command: 'rm x' }, 20)
  permissionAsked(l, MAIN, 'Bash', { command: 'rm x' }, 21)
  expect(Object.keys(l.blocked).sort()).toEqual(['u1', 'u2'])
})

test('calls keep a short key of the input, not the input', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', MAIN, 'Write', { file_path: '/x', content: 'y'.repeat(10_000) }, 10)
  expect(JSON.stringify(l.calls.u1).length).toBeLessThan(200)
  permissionAsked(l, MAIN, 'Write', { content: 'y'.repeat(10_000), file_path: '/x' }, 20)
  expect(Object.keys(l.blocked)).toEqual(['u1'])
})

test('a subagent turn end without a heard turn start clears its calls and causes', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'u1', 'a1', 'Bash', { command: 'x' }, 10)
  permissionAsked(l, 'a1', 'Bash', { command: 'x' }, 11)
  permissionAsked(l, 'a1', 'Read', {}, 12)
  turnEnd(l, 'a1', 's1')
  expect(l.calls).toEqual({})
  expect(l.blocked).toEqual({})
  expect('a1' in l.turns).toBe(false)
})

test('a background agent leaving background_tasks drops its causes', () => {
  const l = empty()
  stop(l, [task('a9')], [], 10)
  turnStart(l, 'a9', 's1')
  permissionAsked(l, 'a9', 'Bash', { command: 'x' }, 10)
  stop(l, [], [], 20)
  expect(l.blocked).toEqual({})
})

test('elicitation blocks after the debounce until its result', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  expect(elicitation(l, MAIN, 'srv', 'e1', 10)).toBe('elicit:srv:e1')
  expect(derive(l, 500)).toBe('working')
  expect(derive(l, 1010)).toBe('blocked')
  elicitationDone(l, 'srv', 'e1')
  expect(derive(l, 1010)).toBe('working')
})

test('ring blocks at once and only the person clears it', () => {
  const l = empty()
  ring(l, '2FA code', 10)
  expect(derive(l, 10)).toBe('blocked')
  turnEnd(l, MAIN, 't1')
  expect(derive(l, 10)).toBe('blocked')
  personPrompted(l)
  expect(l.blocked).toEqual({})
})

test('bells ring on transitions into awaiting and blocked only', () => {
  expect(bell(undefined, 'awaiting')).toBeUndefined()
  expect(bell('working', 'awaiting')).toBe('normal')
  expect(bell('unsure', 'awaiting')).toBe('normal')
  expect(bell('awaiting', 'awaiting')).toBeUndefined()
  expect(bell('working', 'blocked')).toBe('critical')
  expect(bell('blocked', 'blocked')).toBeUndefined()
  expect(bell('working', 'unsure')).toBeUndefined()
  expect(bell('working', 'background')).toBeUndefined()
  expect(bell('background', 'working')).toBeUndefined()
})

test('record carries the spec fields and only visible blockers', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  step(l, MAIN, 5)
  callStart(l, 'u1', MAIN, 'AskUserQuestion', {}, 10)
  const r = record(l, {
    session: 's1', cwd: '/w', branch: 'main',
    tmux: { socket: '/tmp/tmux-501/default', pane: '%3' },
    since: 1, seq: 7, cacheTtl: 300000,
  }, 20)
  expect(r).toMatchObject({
    session: 's1', state: 'working', since: 1, seq: 7, lastRequest: 5, cacheTtl: 300000,
    main: true, tmux: { socket: '/tmp/tmux-501/default', pane: '%3' }, blocked: {},
  })
  expect(r.fg.u1).toMatchObject({ tool: 'AskUserQuestion' })
  expect('calls' in r).toBe(false)
})

test('a turn that ends on a SendMessage waits on the peer, without a bell; later work or a new turn clears it', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'c1', MAIN, 'SendMessage', { to: 'builder', message: 'go' }, 10)
  callEnd(l, 'c1', {}, 11)
  stop(l, [], [], 12)
  turnEnd(l, MAIN, 't1')
  expect(derive(l, 13)).toBe('waiting')
  expect(record(l, { session: 's', cwd: '/', branch: '', tmux: null, since: 0, seq: 1, cacheTtl: 1 }, 13).peer).toBe('builder')
  expect(bell('working', 'waiting')).toBeUndefined()
  turnStart(l, MAIN, 't2') // the reply arrives
  expect(l.peer).toBeUndefined()
  callStart(l, 'c2', MAIN, 'SendMessage', { to: 'builder' }, 20)
  callStart(l, 'c3', MAIN, 'Bash', { command: 'ls' }, 21)
  expect(l.peer).toBeUndefined()
})

test('subagents are live from start to stop, with the model their Agent call asked for', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  callStart(l, 'c1', MAIN, 'Agent', { subagent_type: 'Explore', description: 'map', model: 'haiku', run_in_background: true }, 10)
  callEnd(l, 'c1', {}, 11)
  subagentStart(l, 'a1', 'Explore', 12)
  subagentStart(l, 'a2', 'Plan', 13)
  expect(l.subagents).toEqual({ a1: { type: 'Explore', model: 'haiku', startedAt: 12 }, a2: { type: 'Plan', model: '', startedAt: 13 } })
  stop(l, [], [], 14)
  turnEnd(l, MAIN, 't1')
  expect(derive(l, 15)).toBe('background') // its own subagents still run: not the person's turn
  subagentStop(l, 'a1')
  subagentStop(l, 'a2')
  expect(derive(l, 16)).toBe('awaiting')
})

test('an API error ends the turn failed, ringing critical, until the next main turn', () => {
  const l = empty()
  turnStart(l, MAIN, 't1')
  failure(l, 'rate_limit')
  turnEnd(l, MAIN, 't1')
  expect(derive(l, 1)).toBe('failed')
  expect(bell('working', 'failed')).toBe('critical')
  turnStart(l, MAIN, 't2')
  expect(l.failed).toBeUndefined()
})

test('the task list counts created and completed tasks', () => {
  const l = empty()
  taskEvent(l, false); taskEvent(l, false); taskEvent(l, true)
  expect(l.tasks).toEqual({ created: 2, completed: 1 })
})

test('a keepalive is due once per cache lifetime while the session waits on its own work, for up to four hours', () => {
  const H = 3_600_000, M = 60_000
  const l = empty()
  expect(keepaliveDue(l, 'background', H, 1)).toBe(false) // no request yet: no cache to keep
  l.lastRequest = 1000
  expect(keepaliveDue(l, 'background', H, 1000 + 30 * M)).toBe(false) // half an hour left
  expect(keepaliveDue(l, 'background', H, 1000 + 56 * M)).toBe(true) // four minutes left
  expect(keepaliveDue(l, 'awaiting', H, 1000 + 56 * M)).toBe(false) // the person's turn: not ours to keep
  expect(keepaliveDue(l, 'background', H, 1000 + 61 * M)).toBe(false) // already cold
  for (let k = 1; k <= 4; k++) {
    keepaliveSent(l, l.lastRequest + 56 * M)
    expect(keepaliveDue(l, 'background', H, l.lastRequest + 57 * M)).toBe(false) // sent; its turn has not run
    l.lastRequest += 57 * M // the keepalive turn ran
    expect(keepaliveDue(l, 'background', H, l.lastRequest + 56 * M)).toBe(k < 4) // four hours' worth, then let it go
  }
  personPrompted(l)
  expect(keepaliveDue(l, 'background', H, l.lastRequest + 56 * M)).toBe(true)
  const f = empty()
  f.lastRequest = 1000
  expect(keepaliveDue(f, 'waiting', 5 * M, 1000 + 4.5 * M)).toBe(true) // a 5-minute cache: its last minute
})

test('a subagent the engine lists as ended, or no longer lists, is reaped; a just-started one is kept', () => {
  const l = empty()
  for (const id of ['done', 'gone', 'fresh', 'held', 'running']) subagentStart(l, id, 'general-purpose', id === 'fresh' ? 90_000 : 0)
  reapSubagents(l, [{ id: 'done', status: 'completed' }, { id: 'held', status: 'waiting' }, { id: 'running', status: 'running' }], 100_000)
  expect(Object.keys(l.subagents!).sort()).toEqual(['fresh', 'held', 'running'])
  reapSubagents(l, [{ id: 'held', status: 'waiting', lastRequest: { at: 5 } }, { id: 'running', status: 'running', tokenCount: 10 }, { id: 'fresh', status: 'running' }], 100_000)
  expect(l.subagents!.held).toMatchObject({ status: 'waiting', movedAt: 5 })
  expect(l.subagents!.running.movedAt).toBe(100_000) // a first reading starts the quiet clock
  reapSubagents(l, [{ id: 'held', status: 'waiting' }, { id: 'running', status: 'running', tokenCount: 12 }, { id: 'fresh', status: 'running' }], 105_000)
  expect(l.subagents!.running).toMatchObject({ tokens: 12, movedAt: 105_000 })
  reapSubagents(l, [{ id: 'held', status: 'waiting' }, { id: 'running', status: 'running', tokenCount: 12 }, { id: 'fresh', status: 'running' }], 110_000, { fresh: 108_000 })
  expect(l.subagents!.fresh.movedAt).toBe(108_000) // its transcript was written
  expect(derive(l, 100_000)).toBe('background')
  reapSubagents(l, [], 200_000)
  expect(derive(l, 200_000)).toBe('awaiting') // an interrupted subagent no longer spins forever
})

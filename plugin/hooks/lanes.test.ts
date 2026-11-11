import { expect, test } from 'claude-code/testing'

import { callEnd, callStart, derive, empty, MAIN, step, turnEnd, turnStart } from './lanes'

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

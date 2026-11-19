import { expect, test } from 'claude-code/testing'

import { mask, MAX_CHARS, wouldAsk } from './judge'

test('what would leave is masked: secrets, places, people\'s numbers and money', () => {
  const t = mask('token=abc123 at https://x.y/z on 10.0.0.8, build.srv.internal and media.box.local; mail a@b.co, call 0412 345 678, it costs $341.94. op://Infra/k/credential')
  expect(t).toBe('token=… at <url> on <ip>, <host> and <host>; mail <email>, call <phone>, it costs <amount>. <url>')
})

test('a long message keeps its head and its tail, where the ask usually is', () => {
  const t = mask('a'.repeat(3000) + ' Say go?')
  expect(t.length).toBeLessThanOrEqual(MAX_CHARS + 3)
  expect(t.endsWith('Say go?')).toBe(true)
})

test('an empty answer asks nothing, and a request is sized like the client sizes it', () => {
  expect(wouldAsk('  ')).toBeUndefined()
  expect(wouldAsk('Merge it?')!.tokens).toBeGreaterThan(100)
})

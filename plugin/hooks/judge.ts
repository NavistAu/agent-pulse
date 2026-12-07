// What pulse asks an optional judgment model at a main turn end: does the agent's last message
// leave the work waiting on the person? Opt-in via PULSE_JUDGE_URL (e.g. a local LAN model), so
// nothing leaves the network unless configured; each request is masked and logged locally.

// Masks applied before anything could leave: secrets first, then hosts and personal identifiers.
const MASKS: [RegExp, string][] = [
  [/(token|key|password|secret|bearer)\s*[=:]\s*\S+/gi, '$1=…'],
  [/\b(https?|op|bao|vault):\/\/\S+/gi, '<url>'],
  [/\b\d{1,3}(\.\d{1,3}){3}(\/\d+)?\b/g, '<ip>'],
  [/\b[\w-]+(\.[\w-]+)*\.(internal|lan|local|home\.arpa)\b/gi, '<host>'],
  [/[\w.+-]+@[\w-]+\.[\w.]+/g, '<email>'],
  [/\+?\b\d{2,4}[\s-]?\d{3,4}[\s-]?\d{3,4}\b/g, '<phone>'],
  [/(\$|\bAUD\s?|\bUSD\s?|\bEUR\s?)\s?\d[\d,]*(\.\d+)?k?\b/gi, '<amount>'],
]

export const MAX_CHARS = 2000 // the ask is usually at the end: keep the head and the tail

export function mask(text: string): string {
  let t = text.trim()
  for (const [rx, sub] of MASKS) t = t.replace(rx, sub)
  return t.length <= MAX_CHARS ? t : `${t.slice(0, 600)}\n…\n${t.slice(-1400)}`
}

// The question as measured on the person's labels: its size is part of each call.
export const QUESTION = {
  needs: {
    type: 'noul',
    instructions: 'Does `message` say that the work is waiting on the reader: asking them to act, decide, approve, test, sign in or answer before it can continue?',
    criteria: {
      true: 'It asks the reader something, offers options for them to pick, says something waits on their go, decision, command or check, or hands them a step to do.',
      false: 'It only reports what was done or found, or says what the writer will do next by itself, with nothing asked of the reader.',
    },
  },
}

// Opt-in via PULSE_JUDGE_URL; disabled when unset.
export const DEFAULT_JUDGE_MODEL = 'clef-flash'
export const JUDGE_TIMEOUT = 45_000
export const MAY_NEED = 0.5 // at or above: amber `check`, never a bell

export function parseThreshold(raw: string | undefined): number {
  const n = Number(raw?.trim())
  return Number.isFinite(n) && n > 0 && n <= 1 ? n : MAY_NEED
}

export function parseTimeoutMs(raw: string | undefined): number {
  const s = Number(raw?.trim())
  return Number.isFinite(s) && s > 0 ? Math.round(s * 1000) : JUDGE_TIMEOUT
}

export function judgeHeaders(apiKey: string | undefined): Record<string, string> {
  const h: Record<string, string> = { 'Content-Type': 'application/json' }
  const k = apiKey?.trim()
  if (k) h['Authorization'] = `Bearer ${k}`
  return h
}

export function judgeBody(state: { message: string }, model = DEFAULT_JUDGE_MODEL): string {
  return JSON.stringify({ model, state, questions: QUESTION })
}

// The probability the message waits on the reader, or undefined when the answer is not one.
export function judged(text: string): number | undefined {
  try {
    const p = JSON.parse(text)?.answers?.needs?.noul
    return typeof p === 'number' && p >= 0 && p <= 1 ? p : undefined
  } catch { return undefined }
}

export const WAITING_ON_QUESTION = {
  waiting_on: {
    type: 'choice',
    instructions: 'Who is this coding agent session waiting on now?',
    criteria: {
      person: 'It asks the user a question, offers options to pick, or waits on their approval, decision, test, sign-in, or action.',
      own_work: 'It is waiting on its own background commands, builds, polls, or subagents to finish.',
      peer: 'It is waiting on another agent or peer session to reply.',
      done: 'It finished reporting what was done or found, with nothing asked of the user and nothing pending.',
      unclear: 'It stopped mid-task, hit a limit, or left the next step ambiguous.',
    },
  },
}

// Kev-native (/v1/systemone + meta) training example for opt-in PULSE_DATASET_DIR collection.
export function datasetEntry(
  answer: string,
  ctx: { session: string; state: string; subagents: number; background: number; signal: string; at: number; judgeP?: number },
): string | undefined {
  if (!answer.trim()) return undefined
  return JSON.stringify({
    state: {
      message: mask(answer),
      host: 'claude',
      state: ctx.state,
      subagents: ctx.subagents,
      background: ctx.background,
    },
    questions: { ...WAITING_ON_QUESTION, ...QUESTION },
    meta: {
      at: ctx.at,
      host: 'claude',
      session: ctx.session,
      signal: ctx.signal,
      ...(ctx.judgeP === undefined ? {} : { judge_p: ctx.judgeP }),
    },
  })
}

// One request: the masked state, and its size as the client estimates (body bytes / 4).
export function wouldAsk(answer: string, model = DEFAULT_JUDGE_MODEL): { state: { message: string }; tokens: number } | undefined {
  if (!answer.trim()) return undefined
  const state = { message: mask(answer) }
  return { state, tokens: Math.ceil(JSON.stringify({ model, state, questions: QUESTION }).length / 4) }
}

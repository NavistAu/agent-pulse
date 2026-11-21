// What pulse asks a judgment model at a main turn end: does the agent's last message leave the
// work waiting on the person? Asked of Clef-Flash on the LAN (svc.clef on lan-host, the Jev
// request shape), so nothing leaves the network; each request is also logged locally, masked,
// with its answer (design doc §4).

// Masks applied before anything could leave: secrets first, then what places the person.
const MASKS: [RegExp, string][] = [
  [/(token|key|password|secret|bearer)\s*[=:]\s*\S+/gi, '$1=…'],
  [/\b(https?|op|bao|vault):\/\/\S+/gi, '<url>'],
  [/\b\d{1,3}(\.\d{1,3}){3}(\/\d+)?\b/g, '<ip>'],
  [/\b[\w-]+(\.[\w-]+)*\.(29c\.sh|com\.au|local)\b/gi, '<host>'],
  [/\b29c\.sh\b/g, '<repo>'],
  [/[\w.+-]+@[\w-]+\.[\w.]+/g, '<email>'],
  [/\+?\b(61|0)4\d{2}\s?\d{3}\s?\d{3}\b/g, '<phone>'],
  [/(\$|\bAUD\s?|\bUSD\s?)\s?\d[\d,]*(\.\d+)?k?\b/gi, '<amount>'],
]

export const MAX_CHARS = 2000 // the ask is usually at the end: keep the head and the tail

export function mask(text: string): string {
  let t = text.trim()
  for (const [rx, sub] of MASKS) t = t.replace(rx, sub)
  return t.length <= MAX_CHARS ? t : `${t.slice(0, 600)}\n…\n${t.slice(-1400)}`
}

// The question as measured on the person's labels (design doc §4): its size is part of each call.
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

// Where the judge listens; PULSE_JUDGE_URL overrides it.
export const JUDGE_URL = 'http://judge.local:8089/v1/systemone'
export const JUDGE_TIMEOUT = 45_000 // CPU-bound: about 18 s a call, more when calls queue
export const MAY_NEED = 0.5 // at or above: amber `check`, never a bell (design doc §4)

export function judgeBody(state: { message: string }): string {
  return JSON.stringify({ model: 'clef-flash', state, questions: QUESTION })
}

// The probability the message waits on the reader, or undefined when the answer is not one.
export function judged(text: string): number | undefined {
  try {
    const p = JSON.parse(text)?.answers?.needs?.noul
    return typeof p === 'number' && p >= 0 && p <= 1 ? p : undefined
  } catch { return undefined }
}

// One request: the masked state, and its size as the client estimates (body bytes / 4).
export function wouldAsk(answer: string): { state: { message: string }; tokens: number } | undefined {
  if (!answer.trim()) return undefined
  const state = { message: mask(answer) }
  return { state, tokens: Math.ceil(JSON.stringify({ model: 'jev-1.13.0', state, questions: QUESTION }).length / 4) }
}

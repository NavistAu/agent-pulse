// What pulse would ask a judgment model (Jev) at a main turn end: does the agent's last message
// leave the work waiting on the person? Dry for now: nothing is sent; each would-be request is
// logged locally, masked as it would leave, to measure calls and cost in real use and to review
// what would go out (design doc §4).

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

// One would-be request: the masked state, and its size as the client estimates (body bytes / 4).
export function wouldAsk(answer: string): { state: { message: string }; tokens: number } | undefined {
  if (!answer.trim()) return undefined
  const state = { message: mask(answer) }
  return { state, tokens: Math.ceil(JSON.stringify({ model: 'jev-1.13.0', state, questions: QUESTION }).length / 4) }
}

export type Call = { tool: string; key: string; agent: string; turn: string; startedAt: number } // key: hash of the canonical input
export type Fg = { tool: string; command?: string; description?: string; timeout?: number; startedAt: number; turn: string } // timeout: ms the call asked for
export type AgentRun = { type: string; description: string; startedAt: number; turn: string }
export type BgTask = {
  id: string; type: string; status: string; description: string
  command?: string; agent_type?: string; name?: string; server?: string; tool?: string
  firstSeen: number
  movedAt?: number // a shell's: when its output file was last written
}
export type Cron = { id: string; schedule: string; recurring: boolean; prompt: string }
export type Sub = { type: string; model: string; startedAt: number; status?: string; movedAt?: number } // status: the engine's agent list's; movedAt: when its transcript was last written
export type Cause ={ reason: string; agent: string; turn: string; visibleAt: number }

export type Lanes = {
  main: boolean
  turns: Record<string, string> // agent (MAIN or an agentId) → its current turn id
  stopped: boolean // a Stop arrived during the current main turn
  calls: Record<string, Call> // every in-flight tool call, main and subagent, for permission matching
  fg: Record<string, Fg> // main's foreground tool calls (not Agent)
  agents: Record<string, AgentRun> // main's foreground Agent calls
  background: BgTask[]
  crons: Cron[]
  uncertain: boolean // the last main turn ended with no Stop: background and crons may be stale
  blocked: Record<string, Cause>
  lastRequest: number // last main model request, epoch ms
  title: string
  peer?: string // the main turn's last tool call was a SendMessage to this agent or session: it waits on them, not the person
  belled?: boolean // the normal bell has rung since the person's last prompt: a peer's reply or a background result going quiet again does not ring twice
  failed?: string // the main turn ended on an API error (StopFailure); cleared by the next main turn
  subagents?: Record<string, Sub> // every running subagent, foreground or background, by agent id (SubagentStart/Stop)
  models?: Record<string, string> // Agent calls' requested model, queued by subagent type until its SubagentStart claims one
  tasks?: { created: number; completed: number } // the session's task list, for a progress bar
  keepalive?: { count: number; at: number } // keepalive turns pulse sent while the session waited on its own work, and the last
  compacting?: number // when the main conversation's compaction began, epoch ms; absent when none runs
  rang?: { at: number; critical: boolean } // the last bell this session rang, so the sidebar can say which agent it was
  waits?: { reason: string; at: number } // the agent declared it waits on the person (pulse_wait); cleared by their next prompt
  policyAt?: number // the lastRequest the cache policy last decided for: once per cache lifetime
  judging?: string // the main turn whose end is out with the judge; a newer turn or a prompt clears it
  mayNeed?: number // the judge's p that the last turn end waits on the person, when at or above MAY_NEED
  handover?: 'asked' | 'written' // pulse asked the idle agent for a handover; written once its answer is saved

}

export type State = 'blocked' | 'person' | 'working' | 'unsure' | 'background' | 'sleeping' | 'waiting' | 'awaiting' | 'failed'

declare module 'claude-code' {
  interface PluginState {
    pulse: {
      lanes: Lanes // the session's lanes, kept across mod reloads (hooks/lanes.ts)
      generation: number // bumped by each load of the mod, so an older load's leftover heartbeat stops
      published: { state: State; since: number; seq: number; toast?: string } | null // null after a /clear; the last state published (and reason toasted), so a reload neither re-rings nor resets `since`
    }
  }
}

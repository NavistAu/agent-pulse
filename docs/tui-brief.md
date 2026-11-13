# pulse TUI brief

## What it is for

Show when an agent needs action or intervention, and keep the person from attending to agents that
do not. The worst outcome is a cache miss because a permission or question dialog went unseen.

"Agent" means a Claude session (one per pane). Its subagents, shells and monitors are its work,
counted in the tree and listed only in the inspection pane.

## How a human reads it

Lead with the headline. The eye lands first on what needs action; reading further, or selecting,
reveals more specific detail. Order and hierarchy carry meaning: a model reads a blob, a person
reads top-down and is drawn by colour and motion. Motion is expensive in the periphery: at most one
spinner per agent, so an agent that should be moving and is not stands out.

## States

In order of the attention they need. Each agent is in exactly one.

| State | When | Attention |
|---|---|---|
| asks | a permission, question, plan approval or MCP input is on screen, or the model rang | critical bell + toast; shows the cache running out |
| failed | the turn ended on an API error | critical |
| done | the turn ended, nothing pending, cache warm | normal bell, once per prompt |
| waits | the main loop is idle on something unbounded or far off: a monitor or shell (may have crashed, or be waiting on the person, e.g. a shuhi trust prompt), a wakeup beyond the cache lifetime, a peer | shows what it waits on and how long; grows more prominent with age |
| thinking | the model is generating | none |
| tools | a foreground tool call runs | none; stuck past 3 min |
| compacting | the conversation is being compacted | none |
| delegated | the main loop is idle while its own subagents run | none |
| looping | only a wakeup within the cache lifetime remains | none |
| idle | done, and the cache has expired | none; de-emphasised |

Flags on top of a state: stuck (a foreground call past 3 min, or the heartbeat lost).
A window whose agents are all idle is de-emphasised as a whole (greyed).

## Layout

- A sidebar on the left of a window (narrow; height is plentiful), also usable as a popup.
- Tree, with the lipgloss tree glyphs: tmux session › window › agent › count rows:

      2 web                       (window: tmux index, its colour bar on the left)
        1 claude   ⠹ tools  …     (agent: pane index; one spinner at most)
          shells     5
          subagents  2 sonnet · 4 fable

- Columns carry labels (a header row): state, time in state, context %, cache left, age.
- Numbers are the real tmux window and pane indexes; number keys and mouse clicks jump there.
- The current tmux window and pane are marked (a cursor), apart from the selection.
- Each window gets a colour, also exported to tmux (`@pulse_colour`) so its tab can match.
- Inspection pane for the selected agent: its shells and subagents with commands, ages and models;
  model and effort; branch and worktree; session name; tmux-bridge name and tag; Claude Code
  version and how far behind; burn rate (sparkline); task progress (bar) when it has a task list.
- Truecolour. Colour coding throughout; text at 7:1 contrast on `#080808`.
- Live data only.

## References

Liked: btop, codex's UI, hexyl, lazygit (not bad), gittop's choices, airline-style statuslines.
The coloured left bar and tree glyphs of the "outline" mock. Disliked: herdr (spinner only on the
top-level agent; false "needs input" while idle on its own work; one flat list; its top/bottom
split).

## Data the mod publishes for this

Already: state inputs, lanes, blocked reasons, crons, cache age, tmux pane.
To add: session start (age); context fill and window; cost (burn rate is its rate of change);
Claude Code version; model and effort; per-subagent model counts; task progress (tasks created and
completed); what a wait is on (monitor, shell, wakeup time, peer) and since when; session name.
Read by the TUI from tmux: window and pane indexes, window names, `@tb_name` and the bridge tag.

## Later

- tmux-bridge panes: list a window's marked panes that are not Claude sessions (name, kind) and the
  agents that used them. tb keeps no record of who drove a pane; its view files (`$TMPDIR/tb-views/`,
  an hour) name the calling pane, or tb could record its caller on the pane.
- Burn rate: a form that reads at a glance (the single block glyph appeared and vanished unexplained).

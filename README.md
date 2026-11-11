# pulse

Live state of every Claude Code session in tmux. Each session's mod publishes a record to comb
(`pulse.sessions.<session id>`, renewed every 5 s with a 15 s TTL, so a dead session disappears on
its own). The `pulse` binary (Plan 2) draws tab roll-ups and a TUI from those records.

States: blocked (`!`, critical bell + toast) · working · unsure (a turn ended without a Stop) ·
background · sleeping (only wakeups/crons pending) · awaiting (nothing pending: normal bell).

The model can escalate with the `mcp__pulse__ring` tool; it clears on your next prompt.

Check it: `comb get pulse.sessions`.

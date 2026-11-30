# pulse

Live state of every Claude Code session in tmux. Each session's mod publishes a record to comb
(`pulse.sessions.<session id>`, renewed every 5 s with a 15 s TTL, so a dead session disappears on
its own). The `pulse` binary draws tab badges and a popup tree from those records.

States: blocked (`!`, critical bell + toast) · working · unsure (a turn ended without a Stop) ·
background · sleeping (only wakeups/crons pending) · awaiting (nothing pending: normal bell).

The model can escalate with the `mcp__pulse__ring` tool, or say it cannot go on without you with
`mcp__pulse__wait` (shown as `you`, red, one bell, no keepalive); both clear on your next prompt.

At each turn end, a local decision model (Clef-Flash on lan-host, `svc.clef` in the example.internal repo)
judges whether the agent's last message waits on you. A yes shows as amber `check` (`?` on the tab),
never a bell, until the session moves on. The turn never waits for the answer. `PULSE_JUDGE=0` turns
it off, and `PULSE_JUDGE_URL` points it somewhere else.

Check it: `comb get --global pulse.sessions`.

Pulse needs comb; claude-comb is optional. With claude-comb installed, the prompt-cache state is its reading, not
an estimate: the heartbeat's one `comb io` puts the record and reads `claude.cache` for this session (the session id
is passed in the spawn's `CLAUDE_CODE_SESSION_ID`), and the next record carries `cache: {expiresAt, ttl, warm}` (`expiresAt` null: cold). The keepalive and
handover decisions and the TUI's cache bar use `expiresAt`. Without claude-comb, or with no reading (no statusline yet, comb
down) both fall back to the last request plus a lifetime guessed from `ENABLE_PROMPT_CACHING_1H`.

## The pulse binary

Build: `mise run build` (writes `plugin/bin/pulse`; needs comb's `libbeachcomber`, found beside
`comb` or in Homebrew's lib).

tmux setup, once:

    source-file -q ~/.local/state/pulse/pulse.tmux   # in your tmux config; the mod writes it

and put `#{E:@pulse_tab}` in `window-status-format` and `window-status-current-format`. The file
sets `status-interval 1` (spinners) and binds `prefix C-p` to the popup.

- Tab: one session's lanes (`⠋ ◐ ⣾2`, `! ◐`, `◆ 4m`, `☾12m`), or with several sessions in a
  window, counts per state, most urgent first (`!1 ◆2 ⠋`).
- Popup (`pulse tui`): every session grouped by tmux session and window, with its lanes, timers and
  prompt-cache age. A click or the arrows select; `enter` or `space` jumps to the pane.
- Parking: `M-i` (or `i` in the sidebar) marks a pane's agent idle on purpose (`@pulse_idle`). A
  parked agent, or one whose pane is collapsed (`@precollapse_h`, `M-m`), is drawn faint, needs
  nothing, gets no done bell and no keepalive; it still rings when it asks or fails.
- Handover: when the cache of an idle session over 100k context is about to expire, and no work of
  its own is moving, pulse asks the agent once for a handover. It is saved to
  `~/.local/state/pulse/handover/<session>.md`, and the sidebar shows `handed over`. If you come back
  after the cache has gone cold, `f` replaces the pane with a fresh session that reads the handover.
  That is cheaper than a cold return, and `claude --resume <id>` still opens the old session.
  `PULSE_HANDOVER=0` turns it off.
- Restore: the sidebars remember every agent's tmux session, window, pane, folder and branch, and
  each such window's layout and every pane in it (`~/.local/state/pulse/memory.json`, kept 7 days).
  An agent whose session is gone from a crash or a reboot shows under **remembered**, grouped by the
  window it was in, with its name, Claude Code's title for the session and your last prompt. One you
  ended on purpose (`/exit`, `/clear`, a resume, logout) is forgotten. On a window's heading,
  `enter`/`r` rebuilds the window as it was: every pane, shells and sidebar too, under its layout. On
  an agent: `enter`/`r` resumes it (`claude --resume` where it was), `R` its whole window, `^R` its
  tmux session, `A` everything; `x`, `X`, `^X` forget the same. Nothing restores by itself. After a reboot,
  `pulse restore` in a fresh tmux opens straight on the remembered agents.
- Awake: `pulse awake on` keeps a closed-lid laptop working on battery while agents run
  (`pmset -b disablesleep 1`); a detached watcher turns it off and sleeps the machine at 20%
  battery, or once no session has worked for 30 minutes. `pulse awake off`, `pulse awake status`.
  The sidebar headline shows `awake` while it is on. Off by default. It needs root for `pmset`,
  through a rule added once with `sudo visudo -f /etc/sudoers.d/pulse-awake`:

  ```
  <your-user> ALL=(root) NOPASSWD: /usr/bin/pmset -b disablesleep 0, /usr/bin/pmset -b disablesleep 1
  ```

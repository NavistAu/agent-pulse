# pulse

Live state of every **Claude Code** and **Antigravity CLI (`agy`)** session in tmux. Each session publishes a record to [beachcomber](https://beachcomber.sh) (`comb`) at `pulse.sessions.<session-id>` (renewed every 5 s with a 15 s TTL, so dead sessions expire automatically). The `pulse` binary renders tmux window tab badges, a persistent sidebar, and a popup tree from those records.

## States

- **blocked** (`!`, critical bell + optional toast) — waiting on tool permission, confirmation, or an unanswered interactive dialog detected in the tmux pane (permission prompt, TUI question menu, password/`[y/N]` prompt)
- **you** (`◉`, critical bell + optional toast) — explicitly waiting on you (`mcp__pulse__wait` on Claude Code, `ask_question` on `agy`)
- **fail** (`✗`, critical bell) — API/tool error
- **check** (`?`, amber, no bell) — turn ended abnormally (`unsure`), or optional turn-end judge thinks the reply waits on you
- **working** (`think` / `tools` / `stuck` / `cmpct`) — active turn or foreground tool call
- **background** (`subs` / `waits` / `quiet` / `hung?`) — main loop idle while subagents or background tasks run
- **sleeping** (`loop` / `waits`) — only scheduled wakeups/crons pending
- **done** (`◆`, normal bell) / **idle** (`◇`) — turn finished; for Claude Code, `done → idle` follows prompt-cache expiry, while for `agy` (implicit prefix caching with no fixed TTL) it follows **unseen → seen** when you visit the pane

## Prerequisites

- **tmux**
- **beachcomber (`comb`)** running as your session pub/sub store (`comb get --global pulse.sessions`)
- **Go 1.24+** (when building from source)
- Optional: **`claude-comb`** for exact Claude Code prompt-cache readings (`claude.cache`) instead of TTL estimation
- Optional: **`agent-scanline`** for live `agy` telemetry (`agy_statusline.<conversation-id>`)

## Installation

### Build from source

```sh
mise run build   # or: go build -o plugin/bin/pulse ./cmd/pulse
```

### tmux setup (once)

Add to your `tmux.conf`:

```tmux
source-file -q ~/.local/state/pulse/pulse.tmux
```

and include `#{E:@pulse_tab}` in `window-status-format` and `window-status-current-format`. `pulse.tmux` sets keybindings (`prefix C-p` popup, `C-M-s` sidebar, `prefix s` sidebar across all windows, `M-i` park/unpark) and window colour hooks.

### Claude Code plugin

Install the plugin in `plugin/` (see `plugin/.claude-plugin/plugin.json`). It registers the lifecycle hooks, heartbeat, `mcp__pulse__ring`, and `mcp__pulse__wait`.

### Antigravity CLI (`agy`) plugin

Install or link `agy-plugin/` into your Antigravity CLI plugins directory. It registers `SessionStart`, `PreInvocation`, `PreToolUse` (scoped to `ask_question`), `PostToolUse`, and `Stop` hooks calling `pulse agy-hook`, which maintains a per-session heartbeat merging `agy_statusline.<conversation-id>` from `comb` and watches the transcript for progress and cache anomalies (`thrash` / `reheat`).

## Configuration

All optional features are controlled via environment variables:

| Variable | Default | Description |
| --- | --- | --- |
| `PULSE_JUDGE_URL` | *(unset / off)* | System One (`POST /v1/systemone`) endpoint for an optional turn-end judgment model (receives masked last assistant message; flags amber `check ?` when `p >= threshold`). Works with local/remote [Kev](https://github.com/jaredpalmer/kev), Clef-Flash (`llama-server`), or hosted Jev. Set `PULSE_JUDGE=0` to disable explicitly. |
| `PULSE_JUDGE_MODEL` | `clef-flash` | Model name sent in requests to `PULSE_JUDGE_URL` (e.g. `kev-latest`, `clef-flash`, `jev-1.13.0`). |
| `PULSE_JUDGE_API_KEY` | *(unset)* | Optional Bearer token sent in `Authorization: Bearer <key>` (for hosted Jev or an auth-protected remote server). |
| `PULSE_JUDGE_THRESHOLD` | `0.5` | Probability cutoff in `(0, 1]` for flagging amber `check ?` (e.g. `0.35` for `Kev-4B`, `0.5` for `Clef-Flash` / `Jev`). |
| `PULSE_JUDGE_TIMEOUT` | `45` | Request timeout in seconds (increase for slower CPU-only remote hosts). |
| `PULSE_DATASET_DIR` | *(unset / off)* | Directory for optional local JSONL dataset collection (`YYYY-MM-DD.jsonl`, masked, Kev `/v1/systemone` multi-state schema) for fine-tuning a small decision model such as `Kev-0.8B`. |
| `PULSE_TOAST_DIR` | *(unset / off)* | Directory for optional desktop notification request files (`.req`). When unset, pulse uses tmux bells only. |
| `PULSE_HANDOVER` | `1` | Claude Code only: set to `0` to disable automatic handover prompts before a >100k context cache expires. |
| `PULSE_KEEPALIVE` | `1` | Claude Code only: set to `0` to disable automatic keepalive turns while background work runs. |

### Turn-end judge presets

Any `POST /v1/systemone` decision model works — local, on another LAN host, or hosted:

```sh
# Local or remote Kev (https://github.com/jaredpalmer/kev)
export PULSE_JUDGE_URL="http://127.0.0.1:8009/v1/systemone"   # or http://<lan-host>:8009/v1/systemone
export PULSE_JUDGE_MODEL="kev-latest"
export PULSE_JUDGE_THRESHOLD="0.35"   # recommended for Kev-4B

# Local or remote Clef-Flash (llama-server)
export PULSE_JUDGE_URL="http://<lan-host>:8089/v1/systemone"
export PULSE_JUDGE_MODEL="clef-flash"

# Hosted Jev (TypeSafe API — messages are masked before leaving, but still sent off-host)
export PULSE_JUDGE_URL="https://api.typesafe.ai/v1/systemone"
export PULSE_JUDGE_MODEL="jev-1.13.0"
export PULSE_JUDGE_API_KEY="ts_..."
```

## Features & keybindings

- **Sidebar & popup (`pulse tui [--popup | --sidebar WIDTH]`)**: Sessions grouped by tmux session and window. Click or use `↑`/`↓` (`j`/`k`) to select, `enter`/`space` to jump to the pane, `n`/`tab` for next session needing you, `0`–`9` to jump to a window, `i` to park/unpark, `q`/`esc` to quit.
- **Parking (`M-i` or `i`)**: Marks an agent intentionally idle (`@pulse_idle`). Parked or collapsed panes recede, suppress done bells and keepalives, and still alert on `asks` or `fail`.
- **Handover (Claude Code)**: Before an idle >100k-token cache expires, pulse asks the agent once for a handover saved to `~/.local/state/pulse/handover/<session>.md`. Press `f` in the sidebar to replace the pane with a fresh session from that handover.
- **Cache anomaly detection (`agy`)**: Instead of a cache TTL bar, `pulse` tracks recent `PLANNER_RESPONSE` token counts and surfaces actionable findings only when triggered — **prefix thrashing** (`≥3` rapid turns `<2m` apart with `<50%` cache hit on `≥20k` ctx) or **repeated cold re-prefills** (`≥2` cold turns on `≥100k` ctx → suggests `/compact`).
- **Restore (`pulse restore`)**: Remembers live agents' tmux layout, panes, folders, and branches for 7 days (`~/.local/state/pulse/memory.json`). Agents ended intentionally (`/exit`, `/clear`, etc.) are forgotten; sessions lost to a crash or reboot appear under **remembered** (`r`/`R`/`^R`/`A` to resume, `x`/`X`/`^X` to forget).
- **Awake (macOS, optional)**: `pulse awake on|off|status` keeps a closed-lid MacBook awake on battery while agents are busy (`pmset -b disablesleep 1`), auto-disabling at 20% battery or after 30m idle. Requires a one-time `sudo visudo -f /etc/sudoers.d/pulse-awake` rule:

  ```sudoers
  <your-user> ALL=(root) NOPASSWD: /usr/bin/pmset -b disablesleep 0, /usr/bin/pmset -b disablesleep 1
  ```

## License

MIT — see [LICENSE](LICENSE).

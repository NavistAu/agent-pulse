# Security Policy

## Reporting a vulnerability

Report privately via GitHub Security Advisories:
`https://github.com/navistau/agent-pulse/security/advisories/new`

Do not open a public issue for a suspected vulnerability.

## Supported versions

Only the latest release is supported. Please upgrade before reporting, if possible.

## In scope

- The `pulse` binary (hook input handling, tmux pane/command invocation, `pulse awake` power management wrapper, and optional judge payload masking).
- The Claude Code (`plugin/`) and Antigravity CLI (`agy-plugin/`) hook scripts.

## Out of scope

- Claude Code, Antigravity CLI, tmux, or beachcomber (`comb`) themselves — report those upstream.

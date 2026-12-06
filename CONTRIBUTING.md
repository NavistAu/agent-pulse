# Contributing to pulse

Thanks for your interest in contributing!

## Getting started

```sh
git clone https://github.com/navistau/agent-pulse.git
cd agent-pulse
go test ./...
go build -o plugin/bin/pulse ./cmd/pulse
```

## Checks before opening a PR

```sh
go vet ./...
go test ./...
```

## Branch workflow

- **`develop`** is the integration branch — open PRs against `develop`.
- **`main`** is the release branch; merges from `develop` to `main` are gated on CI.

## Scope & design bar

- Keep hook handlers fast and non-blocking (never block a lifecycle hook on network I/O).
- Keep optional integrations (turn-end judge, desktop toasts, `claude-comb`) strictly opt-in via environment variables with clean fallbacks when unconfigured.
- Keep `pulse` usable for both Claude Code and Antigravity CLI (`agy`) sessions in the same tmux server.

# Changelog

All notable changes to `pulse` will be documented in this file.

## [Unreleased]

### Added
- Native **Antigravity CLI (`agy`)** support (`agy-plugin/`, `internal/agy/`): lifecycle hooks, background heartbeat merging `agy_statusline.<conversation-id>`, seen/unseen `done → idle` classification, `ask_question` → `person` alerts, abnormal `terminationReason` → `unsure`, real `MovedAt` progress tracking, async turn-end judge, and actionable cache anomaly alerts (`thrash` / `reheat`).
- `LICENSE` (MIT), `CODE_OF_CONDUCT.md`, `CONTRIBUTING.md`, `SECURITY.md`, and GitHub Actions CI/release workflows.

### Changed
- Made the turn-end judge (`PULSE_JUDGE_URL`, `PULSE_JUDGE_MODEL`) and file-based toast queue (`PULSE_TOAST_DIR`) strictly opt-in via environment variables with no hardcoded hosts or paths.
- Deleting (`x`) a remembered session now keeps the caret in the remembered list instead of jumping back to the current live session.

## [0.7.2] - 2026-11-30

### Changed
- Non-interactive (`-p`) and SDK Claude Code runs publish nothing and ring no bells.

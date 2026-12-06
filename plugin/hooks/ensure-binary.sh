#!/bin/bash
set -euo pipefail

# ensure-binary.sh — SessionStart hook for pulse
# Downloads the matching pulse release binary from GitHub Releases into
# ${CLAUDE_PLUGIN_DATA}/bin/pulse when a local dev binary is not present.

PLUGIN_ROOT="${CLAUDE_PLUGIN_ROOT}"
DATA_DIR="${CLAUDE_PLUGIN_DATA}"
BINARY="pulse"
REPO="navistau/agent-pulse"
INSTALLER_URL="https://raw.githubusercontent.com/navistau/claude-plugins/main/install-gh-release.sh"

# Local dev build beside the plugin wins if present.
if [[ -x "${PLUGIN_ROOT}/bin/${BINARY}" ]]; then
  exit 0
fi

VERSION=$(python3 -c "import json; print(json.load(open('${PLUGIN_ROOT}/.claude-plugin/plugin.json'))['version'])")
VERSION_FILE="${DATA_DIR}/.binary-version"

if [[ -x "${DATA_DIR}/bin/${BINARY}" ]] && [[ -f "$VERSION_FILE" ]] && [[ "$(cat "$VERSION_FILE")" == "$VERSION" ]]; then
  exit 0
fi

mkdir -p "${DATA_DIR}/bin"
curl -fsSL "$INSTALLER_URL" | bash -s -- \
  --repo "$REPO" \
  --binary "$BINARY" \
  --version "$VERSION" \
  --dest "${DATA_DIR}/bin" || {
  echo "ensure-binary: failed to download ${BINARY} v${VERSION} (will retry next session)." >&2
  exit 0
}

echo "$VERSION" > "$VERSION_FILE"

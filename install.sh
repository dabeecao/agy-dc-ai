#!/usr/bin/env bash
set -euo pipefail

# One-command installer for agy-dc-ai on Linux and macOS.
# Builds the binary, installs the background service + Antigravity desktop hook,
# installs the DC AI Studio Antigravity plugin, and verifies gateway health.

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_DIR="${HOME}/.local/bin"
BIN_PATH="${BIN_DIR}/agy-dc-ai"

if ! command -v go >/dev/null 2>&1; then
  echo "Error: Go 1.26+ is required to build agy-dc-ai from source." >&2
  exit 1
fi

echo "==> Building agy-dc-ai..."
mkdir -p "${BIN_DIR}"
(cd "${REPO_DIR}" && go build -trimpath -ldflags="-s -w" -o "${BIN_PATH}" ./cmd/agy-dc-ai)
chmod 755 "${BIN_PATH}"
echo "✓ Installed binary: ${BIN_PATH}"

echo "==> Installing background service & Antigravity integration..."
"${BIN_PATH}" install --sync

echo "==> Installing Antigravity plugin (DC AI Studio, MCP)..."
"${BIN_PATH}" install-plugin --source "${REPO_DIR}/plugin"

echo "==> Running diagnostics..."
"${BIN_PATH}" doctor || true

echo ""
echo "Ready!"
echo "  1. Open Antigravity IDE -> right pane -> DC AI Studio"
echo "  2. Account tab -> paste your DC AI API key -> Save key & load models"
echo "     (or from a terminal: agy-dc-ai login)"
if [[ ":${PATH}:" != *":${BIN_DIR}:"* ]]; then
  echo ""
  echo "Note: Add ${BIN_DIR} to your PATH if you want to run \`agy-dc-ai\` from a terminal:"
  echo "  export PATH=\"\$HOME/.local/bin:\$PATH\""
fi

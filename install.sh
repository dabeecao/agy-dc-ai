#!/usr/bin/env bash
set -euo pipefail

# Universal installer for agy-dc-ai on Linux and macOS.
# Supports both:
#   1. Remote one-liner (pre-built GitHub Release binary + SHA-256 verification)
#   2. Local source build (`./install.sh` inside a git clone with Go 1.26+)

REPO="${AGY_DC_AI_REPO:-dabeecao/agy-dc-ai}"
BIN_DIR="${AGY_DC_AI_BIN_DIR:-${HOME}/.local/bin}"
BIN_PATH="${BIN_DIR}/agy-dc-ai"
TAG="${AGY_DC_AI_VERSION:-}"
FORCE_RELEASE=0
FORCE_SOURCE=0

usage() {
  cat <<'EOF'
Usage: install.sh [--release | --from-source] [--version vX.Y.Z]

Options:
  --release          Download pre-built binary from GitHub Releases
  --from-source      Build binary from the local repository checkout (requires Go 1.26+)
  --version vX.Y.Z   Install a specific release tag (implies --release)
  -h, --help         Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --release)
      FORCE_RELEASE=1
      ;;
    --from-source)
      FORCE_SOURCE=1
      ;;
    --version)
      shift
      if [ "$#" -eq 0 ] || [ -z "$1" ]; then
        echo "Error: --version requires a value (e.g. v0.2.0)." >&2
        exit 1
      fi
      TAG="$1"
      FORCE_RELEASE=1
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
  shift
done

if [ "${FORCE_RELEASE}" -eq 1 ] && [ "${FORCE_SOURCE}" -eq 1 ]; then
  echo "Error: --release and --from-source cannot be used together." >&2
  exit 1
fi

SCRIPT_PATH="${BASH_SOURCE[0]:-}"
REPO_DIR=""
if [ -n "${SCRIPT_PATH}" ] && [ -f "${SCRIPT_PATH}" ]; then
  REPO_DIR="$(cd "$(dirname "${SCRIPT_PATH}")" && pwd)"
fi

HAS_LOCAL_SOURCE=0
if [ -n "${REPO_DIR}" ] && [ -f "${REPO_DIR}/go.mod" ] && [ -f "${REPO_DIR}/cmd/agy-dc-ai/main.go" ]; then
  HAS_LOCAL_SOURCE=1
fi

USE_SOURCE=0
if [ "${FORCE_SOURCE}" -eq 1 ]; then
  if [ "${HAS_LOCAL_SOURCE}" -ne 1 ]; then
    echo "Error: --from-source requires running from inside a local agy-dc-ai clone." >&2
    exit 1
  fi
  USE_SOURCE=1
elif [ "${FORCE_RELEASE}" -eq 0 ] && [ -z "${TAG}" ] && [ "${HAS_LOCAL_SOURCE}" -eq 1 ]; then
  USE_SOURCE=1
fi

detect_platform() {
  local uname_s uname_m
  uname_s="$(uname -s)"
  uname_m="$(uname -m)"
  case "${uname_s}" in
    Linux)  OS="linux" ;;
    Darwin) OS="darwin" ;;
    *)
      echo "Error: Unsupported OS '${uname_s}'. Use install.ps1 on Windows." >&2
      exit 1
      ;;
  esac
  case "${uname_m}" in
    x86_64|amd64)   ARCH="amd64" ;;
    arm64|aarch64)  ARCH="arm64" ;;
    *)
      echo "Error: Unsupported architecture '${uname_m}'." >&2
      exit 1
      ;;
  esac
}

download_file() {
  local url="$1" dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --proto '=https' --tlsv1.2 -o "${dest}" "${url}"
  elif command -v wget >/dev/null 2>&1; then
    wget -q --https-only -O "${dest}" "${url}"
  else
    echo "Error: curl or wget is required to download release artifacts." >&2
    exit 1
  fi
}

compute_sha256() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${file}" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${file}" | awk '{print tolower($1)}'
  else
    echo "Error: sha256sum or shasum is required to verify download integrity." >&2
    exit 1
  fi
}

mkdir -p "${BIN_DIR}"
TMP_BIN="${BIN_DIR}/.agy-dc-ai.tmp.$$"
TMP_DIR=""
cleanup() {
  rm -f "${TMP_BIN}" 2>/dev/null || true
  if [ -n "${TMP_DIR}" ]; then
    rm -rf "${TMP_DIR}" 2>/dev/null || true
  fi
}
trap cleanup EXIT

if [ "${USE_SOURCE}" -eq 1 ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "Error: Go 1.26+ is required to build agy-dc-ai from source (or re-run with --release)." >&2
    exit 1
  fi
  echo "==> Syncing embedded plugin assets..."
  rm -rf "${REPO_DIR}/internal/plugin/dist"
  mkdir -p "${REPO_DIR}/internal/plugin/dist"
  cp -r "${REPO_DIR}/plugin/." "${REPO_DIR}/internal/plugin/dist/"

  VERSION="$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "${REPO_DIR}/plugin/plugin.json" | head -n 1)"
  [ -n "${VERSION}" ] || VERSION="0.2.2"

  echo "==> Building agy-dc-ai v${VERSION} from source..."
  (cd "${REPO_DIR}" && go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "${TMP_BIN}" ./cmd/agy-dc-ai)
  chmod 755 "${TMP_BIN}"
  mv -f "${TMP_BIN}" "${BIN_PATH}"
  echo "✓ Installed binary: ${BIN_PATH}"

  echo "==> Installing background service & Antigravity integration..."
  "${BIN_PATH}" install --sync

  echo "==> Installing Antigravity plugin (DC AI Studio, MCP)..."
  "${BIN_PATH}" install-plugin --source "${REPO_DIR}/plugin"
else
  detect_platform
  ASSET="agy-dc-ai-${OS}-${ARCH}"
  if [ -n "${TAG}" ]; then
    case "${TAG}" in
      v*) ;;
      *) TAG="v${TAG}" ;;
    esac
    BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
    echo "==> Installing agy-dc-ai ${TAG} (${OS}/${ARCH}) from GitHub Releases..."
  else
    BASE_URL="https://github.com/${REPO}/releases/latest/download"
    echo "==> Installing latest agy-dc-ai (${OS}/${ARCH}) from GitHub Releases..."
  fi

  TMP_DIR="$(mktemp -d)"
  ASSET_TMP="${TMP_DIR}/${ASSET}"
  SUMS_TMP="${TMP_DIR}/SHA256SUMS.txt"

  download_file "${BASE_URL}/SHA256SUMS.txt" "${SUMS_TMP}"
  download_file "${BASE_URL}/${ASSET}" "${ASSET_TMP}"

  EXPECTED_SHA="$(awk -v target="${ASSET}" '{sub(/^\*/, "", $2); if ($2 == target) {print tolower($1); exit}}' "${SUMS_TMP}")"
  if [ -z "${EXPECTED_SHA}" ]; then
    echo "Error: SHA256SUMS.txt does not contain checksum for ${ASSET}." >&2
    exit 1
  fi
  ACTUAL_SHA="$(compute_sha256 "${ASSET_TMP}")"
  if [ "${ACTUAL_SHA}" != "${EXPECTED_SHA}" ]; then
    echo "Error: SHA-256 verification failed for ${ASSET} (got ${ACTUAL_SHA}, expected ${EXPECTED_SHA})." >&2
    exit 1
  fi
  echo "✓ Verified SHA-256 checksum"

  cp "${ASSET_TMP}" "${TMP_BIN}"
  chmod 755 "${TMP_BIN}"
  mv -f "${TMP_BIN}" "${BIN_PATH}"
  echo "✓ Installed binary: ${BIN_PATH}"

  echo "==> Installing background service & Antigravity integration..."
  "${BIN_PATH}" install --sync

  echo "==> Installing embedded Antigravity plugin (DC AI Studio, MCP)..."
  "${BIN_PATH}" install-plugin
fi

echo "==> Running diagnostics..."
"${BIN_PATH}" doctor || true

echo ""
echo "Ready!"
echo "  1. Open Antigravity IDE -> right pane -> DC AI Studio"
echo "  2. Account tab -> paste your DC AI API key -> Save key & load models"
echo "     (or from a terminal: agy-dc-ai login)"
echo "  3. Future updates: agy-dc-ai update"
if [[ ":${PATH}:" != *":${BIN_DIR}:"* ]]; then
  echo ""
  echo "Note: Add ${BIN_DIR} to your PATH if you want to run \`agy-dc-ai\` from a terminal:"
  echo "  export PATH=\"\$HOME/.local/bin:\$PATH\""
fi

#!/usr/bin/env bash
# Thin repo quality gate shim. Copy to scripts/gate.sh and edit settings below.
set -uo pipefail

TOOLBOX="${LLM_TOOLBOX:-$HOME/Documents/llm_skill_toolbox}"

# Per-repo gate settings (0 disables numeric limits and dash-only prose check).
export GATE_MAX_LINES=0            # max lines for code files
export GATE_MAX_DOC_LINES=0        # max lines for .md files
export GATE_MAX_LINE_WIDTH=0       # max columns for code files (tabs = 4)
export GATE_CHECK_DASHES=0         # 1 checks prose files for em/en dashes
export GATE_EXCLUDE=""             # comma-separated excluded prefixes (e.g. vendor/)
export GATE_STYLE_CMD=""           # optional style script run with [--full] --base REF
export GATE_FAST_TEST_CMD=""       # override fast tests (default: go test -short ./...)
export GATE_FULL_TEST_CMD=""       # override full tests (default: go/cargo/npm test)
export GATE_MAX_PROBLEM_LINES=20   # max problem lines printed per failing step
export GATE_JSCPD_VERSION="5.4.3"  # pinned jscpd npm version

if [ ! -d "$TOOLBOX/cmd/gate" ] || ! command -v go >/dev/null 2>&1; then
  echo "gate: error: missing $TOOLBOX/cmd/gate or go (set LLM_TOOLBOX)" >&2
  exit 2
fi

cache="${XDG_CACHE_HOME:-$HOME/.cache}/llm-toolbox-guards"
mkdir -p "$cache" || exit 2
cache=$(cd "$cache" && pwd) || exit 2
toolbox=$(cd "$TOOLBOX" && pwd) || exit 2
bin="$cache/gate-$(printf '%s' "$toolbox" | cksum | cut -d' ' -f1)"
tmp=$(mktemp "$cache/gate.XXXXXX") || exit 2
trap 'rm -f "$tmp"' EXIT INT TERM
go -C "$toolbox" build -o "$tmp" ./cmd/gate || exit 2
mv -f "$tmp" "$bin" || exit 2

script_dir=$(cd "$(dirname "$0")" && pwd) || exit 2
if [ "$(basename "$script_dir")" = "scripts" ]; then
  repo_root=$(cd "$script_dir/.." && pwd) || exit 2
  exec "$bin" --root "$repo_root" "$@"
fi
exec "$bin" "$@"

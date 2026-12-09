#!/usr/bin/env bash
# Build avalanchego and deploy to production hosts (nc3 local + hz_ds remote).
# Intended to run as root on nc3 (via sudo from the Actions runner).
#
# Usage:
#   scripts/deploy-prod.sh [git-sha]
# Env:
#   SKIP_BUILD=1          use existing build/avalanchego
#   SKIP_REMOTE=1         only deploy local host
#   REMOTE_HOSTS=hz_ds    space-separated ssh hosts (default: hz_ds)
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
SHA=${1:-$(git -C "$ROOT" rev-parse --short=12 HEAD)}
BIN="$ROOT/build/avalanchego"
REMOTE_HOSTS=${REMOTE_HOSTS:-hz_ds}
SSH_OPTS=${SSH_OPTS:--o BatchMode=yes -o ConnectTimeout=15 -o IdentitiesOnly=yes}

if [[ "${SKIP_BUILD:-0}" != 1 ]]; then
  echo "==> build ($SHA)"
  export GOTOOLCHAIN=${GOTOOLCHAIN:-auto}
  # Prefer a modern Go if present
  if [[ -x /usr/local/go/bin/go ]]; then
    export PATH="/usr/local/go/bin:$PATH"
  fi
  bash "$ROOT/scripts/build.sh"
fi

test -f "$BIN"
chmod +x "$BIN"
echo "==> built: $(file "$BIN")"
"$BIN" --version 2>&1 | head -5 || true

REMOTE_SCRIPT="$ROOT/scripts/deploy-prod-remote.sh"
test -x "$REMOTE_SCRIPT" || chmod +x "$REMOTE_SCRIPT"

echo "==> deploy local (nc3)"
bash "$REMOTE_SCRIPT" "$BIN" "$SHA" "nc3:$(hostname)"

if [[ "${SKIP_REMOTE:-0}" == 1 ]]; then
  echo "SKIP_REMOTE=1 — done"
  exit 0
fi

for host in $REMOTE_HOSTS; do
  echo "==> deploy remote $host"
  remote_tmp="/tmp/avalanchego.$SHA.$$"
  scp $SSH_OPTS "$BIN" "$host:$remote_tmp"
  scp $SSH_OPTS "$REMOTE_SCRIPT" "$host:/tmp/deploy-prod-remote.sh"
  ssh $SSH_OPTS "$host" \
    "bash /tmp/deploy-prod-remote.sh '$remote_tmp' '$SHA' '$host' && rm -f '$remote_tmp' /tmp/deploy-prod-remote.sh"
done

echo "==> all hosts deployed ($SHA)"

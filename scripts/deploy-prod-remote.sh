#!/usr/bin/env bash
# Install a new avalanchego binary and restart the systemd unit.
# Usage: deploy-prod-remote.sh /path/to/new-binary <git-sha> [host-label]
set -euo pipefail

NEW_BIN=${1:?new binary path required}
GIT_SHA=${2:-unknown}
HOST_LABEL=${3:-$(hostname)}
DEST_DIR=${AVALANCHE_NODE_DIR:-/root/avalanche-node}
DEST="$DEST_DIR/avalanchego"
SERVICE=${AVALANCHE_SERVICE:-avalanchego.service}
LOCK_FILE=${AVALANCHE_DEPLOY_LOCK:-/tmp/avalanchego-deploy.lock}
START_TIMEOUT=${AVALANCHE_START_TIMEOUT:-180}
HEALTH_URL=${AVALANCHE_HEALTH_URL:-http://127.0.0.1:9650/ext/info}

if [[ ! -x "$NEW_BIN" && ! -f "$NEW_BIN" ]]; then
  echo "missing binary: $NEW_BIN" >&2
  exit 1
fi

exec 9>"$LOCK_FILE"
if ! flock -n 9; then
  echo "another deploy is in progress (lock $LOCK_FILE)" >&2
  exit 1
fi

mkdir -p "$DEST_DIR"
ts=$(date +%Y%m%d_%H%M%S)
if [[ -f "$DEST" ]]; then
  bak="$DEST.bak.pre-deploy.$ts"
  cp -a "$DEST" "$bak"
  echo "backup: $bak"
fi

install -m 0755 "$NEW_BIN" "$DEST"
cat > "$DEST_DIR/avalanchego.version" <<VER
avalanchego tuned (b1u3h4t/avalanchego-tuned)
commit: $GIT_SHA
installed: $(date -Iseconds)
host: $HOST_LABEL
backup: avalanchego.bak.pre-deploy.$ts
VER

echo "==> restart $SERVICE"
systemctl restart "$SERVICE"

deadline=$((SECONDS + START_TIMEOUT))
ok=0
while (( SECONDS < deadline )); do
  if systemctl is-active --quiet "$SERVICE"; then
    if curl -fsS --connect-timeout 2 --max-time 5 \
      -H 'content-type: application/json' \
      -d '{"jsonrpc":"2.0","id":1,"method":"info.getNodeVersion"}' \
      "$HEALTH_URL" >/tmp/avalanchego-health.json 2>/dev/null; then
      echo "health ok: $(tr -d '\n' </tmp/avalanchego-health.json | head -c 200)"
      ok=1
      break
    fi
  fi
  sleep 3
done

if [[ "$ok" != 1 ]]; then
  echo "deploy failed: service/health not ready within ${START_TIMEOUT}s" >&2
  systemctl status "$SERVICE" --no-pager || true
  journalctl -u "$SERVICE" -n 80 --no-pager || true
  # rollback
  if [[ -f "$DEST.bak.pre-deploy.$ts" ]]; then
    echo "rolling back to previous binary" >&2
    install -m 0755 "$DEST.bak.pre-deploy.$ts" "$DEST"
    systemctl restart "$SERVICE" || true
  fi
  exit 1
fi

echo "==> deployed $GIT_SHA on $HOST_LABEL"
systemctl is-active "$SERVICE"

#!/usr/bin/env bash
# Starts the built binary, waits until it is ready, sends SIGTERM (what Kubernetes
# sends before stopping a pod) and checks that Pulse drains and exits with code 0.
set -euo pipefail
BIN=${1:-./bin/pulse}
CFG=$(mktemp)
LOG=$(mktemp)
cat > "$CFG" <<'JSON'
{"interval":"2s","timeout":"1s","targets":[{"name":"self","url":"http://127.0.0.1:18080/healthz"}]}
JSON
"$BIN" -config "$CFG" -addr 127.0.0.1:18080 >"$LOG" 2>&1 &
PID=$!
for _ in $(seq 1 50); do
  curl -fs http://127.0.0.1:18080/readyz >/dev/null && break
  sleep 0.2
done
curl -fs http://127.0.0.1:18080/readyz >/dev/null || { echo "never became ready"; cat "$LOG"; exit 1; }
kill -TERM "$PID"
if wait "$PID"; then code=0; else code=$?; fi
cat "$LOG"
[ "$code" -eq 0 ] || { echo "exit code $code, expected 0"; exit 1; }
grep -q '"pulse stopped cleanly"' "$LOG" || { echo "no clean-shutdown log line"; exit 1; }
echo "graceful shutdown OK"

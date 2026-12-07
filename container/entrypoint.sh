#!/bin/sh
# Creates /etc/hexarch/config.json from environment variables on first start, then runs hexarch.
set -eu
CFG="${HEXARCH_CONFIG:-/etc/hexarch/config.json}"
if [ ! -f "$CFG" ]; then
  : "${HEXARCH_DATABASE_URL:=}"
  cat >"$CFG" <<JSON
{
  "node_id": "${HEXARCH_NODE_ID:-$(hostname)}",
  "role": "${HEXARCH_ROLE:-active}",
  "data_dir": "/var/lib/hexarch",
  "listen": ":8443",
  "public_host": "${HEXARCH_PUBLIC_HOST:-localhost}",
  "disk_globs": ["${HEXARCH_DISK_GLOB:-/srv/hexarch/disks/*}"]
}
JSON
  echo "wrote $CFG"
fi
# The database URL is read from HEXARCH_DATABASE_URL at start (never written to disk by this script).
# Wait for PostgreSQL when one is configured (the server itself also retries for 30 s).
if [ -n "${HEXARCH_DATABASE_URL:-}" ] && command -v pg_isready >/dev/null 2>&1; then
  i=0; until pg_isready -d "$HEXARCH_DATABASE_URL" -q 2>/dev/null || [ $i -ge 30 ]; do i=$((i+1)); sleep 1; done
fi
exec /usr/local/bin/hexarch "$@" --config "$CFG"

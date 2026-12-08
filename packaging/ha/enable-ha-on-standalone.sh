#!/usr/bin/env bash
# Add HA to a STANDALONE HexArch server (installed with container/hexarch-setup.sh
# or packaging/ha/install-server1.sh). Makes its PostgreSQL accept a replica:
# creates the replication user + slot and a pg_hba rule, then restarts the db.
# After this, run packaging/ha/install-server2.sh on the second server.
#   sudo HEXARCH_REPL_PASS='...' PEER_IP=192.168.10.12 bash enable-ha-on-standalone.sh
set -euo pipefail
[ "$(id -u)" = 0 ] || { echo "run as root"; exit 1; }
PEER_IP="${PEER_IP:-}"
[ -n "$PEER_IP" ] || read -rp "Second server's IP: " PEER_IP
if [ -z "${HEXARCH_REPL_PASS:-}" ]; then
  HEXARCH_REPL_PASS="$(tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24)"
  echo "Replication password (needed by install-server2.sh, shown once): $HEXARCH_REPL_PASS"
fi
DB="$(docker ps --format '{{.Names}}' | grep -m1 'hexarch.*db\|db.*hexarch' || true)"
DB="${DB:-hexarch-db-1}"
docker exec "$DB" psql -U hexarch -qc "CREATE USER hexarch_repl WITH REPLICATION LOGIN PASSWORD '${HEXARCH_REPL_PASS}'" 2>/dev/null \
  || docker exec "$DB" psql -U hexarch -qc "ALTER ROLE hexarch_repl WITH REPLICATION LOGIN PASSWORD '${HEXARCH_REPL_PASS}'"
docker exec "$DB" psql -U hexarch -qc "SELECT pg_create_physical_replication_slot('hexarch_s2', true)" 2>/dev/null || true
# one -c per statement: psql wraps a multi-statement -c in an implicit
# transaction (PG15+), and ALTER SYSTEM cannot run inside a transaction block
for stmt in "wal_log_hints=on" "max_wal_senders=10" "wal_keep_size='1GB'" "hot_standby=on"; do
  docker exec "$DB" psql -U hexarch -qc "ALTER SYSTEM SET $stmt"
done
# allow replication from the peer
HBA="$(docker exec "$DB" psql -U hexarch -tAc 'SHOW hba_file')"
docker exec "$DB" sh -c "grep -q hexarch_repl '$HBA' || echo \"host replication hexarch_repl ${PEER_IP}/32 scram-sha-256\" >> '$HBA'"
docker exec "$DB" psql -U hexarch -qc "SELECT pg_reload_conf()"
# wal_log_hints needs a restart to take effect
docker restart "$DB" >/dev/null
for i in $(seq 1 30); do docker exec "$DB" pg_isready -U hexarch >/dev/null 2>&1 && break; sleep 2; done
echo "HA enabled on this node. Next: run install-server2.sh on ${PEER_IP},"
echo "then open the dashboard -> High availability -> Add a second server."
echo "Note: a standalone node runs fully on its own; this only ADDS the standby path."

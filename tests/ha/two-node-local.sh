#!/usr/bin/env bash
# Two real HexArch server processes on one machine sharing one set of "disk" folders, each with
# its own PostgreSQL catalog. Runs `hexarch verify-ha -switchover` against them: switch to the
# standby and back, with the mount and unmount hooks. No VIP (needs root and a real NIC).
# Needs: a hexarch binary (HX, default /tmp/hx) and a PostgreSQL admin URL (PGADMIN).
set -euo pipefail
HX="${HX:-/tmp/hx}"
PGADMIN="${PGADMIN:-postgresql://postgres:@/postgres?host=/tmp/pgdata}"
W="${W:-/tmp/ha-local}"
PW='Ha-Passw0rd!2026x'
rm -rf "$W"; mkdir -p "$W"/{a,b,mnt} "$W"/bays/bay0{1,2,3}
psql "$PGADMIN" -qc "DROP DATABASE IF EXISTS hxa WITH (FORCE)" -c "DROP DATABASE IF EXISTS hxb WITH (FORCE)" -c "CREATE DATABASE hxa" -c "CREATE DATABASE hxb"
PGHOST="${PGADMIN#*host=}"; PGHOST="${PGHOST%%&*}"
urlfor(){ echo "postgresql://postgres:@/$1?host=$PGHOST"; }
cfg(){ # name role port db
cat >"$W/$1.json" <<JSON
{"node_id":"$1","role":"$2","data_dir":"$W/${1: -1}","database_url":"$(urlfor $4)","listen":"127.0.0.1:$3","disk_globs":["$W/bays/bay*"],"allow_non_mountpoint":true,"no_tls":true,"peer_token":"local-test-token","public_host":"127.0.0.1"}
JSON
}
cfg hx-a active 18091 hxa; cfg hx-b standby 18092 hxb
export HEXARCH_PASSWORD="$PW"
HEXARCH_CONFIG="$W/hx-a.json" "$HX" user add admin admin >/dev/null
HEXARCH_CONFIG="$W/hx-b.json" "$HX" user add admin admin >/dev/null
# hooks: the "mount" creates a marker the test can see, the "umount" removes it
HEXARCH_CONFIG="$W/hx-b.json" "$HX" setting set ha_mount_command "touch $W/mnt/mounted-on-b-or-a" >/dev/null
HEXARCH_CONFIG="$W/hx-b.json" "$HX" setting set ha_umount_command "rm -f $W/mnt/mounted-on-b-or-a" >/dev/null
HEXARCH_CONFIG="$W/hx-b.json" "$HX" setting set ha_fence_command "true" >/dev/null
"$HX" serve --config "$W/hx-a.json" >"$W/a.log" 2>&1 & PA=$!
"$HX" serve --config "$W/hx-b.json" >"$W/b.log" 2>&1 & PB=$!
trap 'kill $PA $PB 2>/dev/null || true' EXIT
for i in $(seq 1 30); do curl -sf 127.0.0.1:18091/api/v1/health >/dev/null && curl -sf 127.0.0.1:18092/api/v1/health >/dev/null && break; sleep 1; done
A=http://127.0.0.1:18091/api/v1
T=$(curl -s -X POST $A/auth/login -H 'content-type: application/json' -d "{\"name\":\"admin\",\"password\":\"$PW\"}" | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
H="Authorization: Bearer $T"
for d in 1 2 3; do curl -sf -H "$H" -X POST $A/disks/init -H 'content-type: application/json' -d "{\"path\":\"$W/bays/bay0$d\"}" >/dev/null; done
IDS=$(curl -s -H "$H" $A/disks | python3 -c 'import sys,json;print(json.dumps([d["disk_id"] for d in json.load(sys.stdin)]))')
curl -sf -H "$H" -X POST $A/sets -H 'content-type: application/json' -d "{\"profile\":\"P1\",\"disks\":$(python3 -c "import json;print(json.dumps(json.loads('$IDS')[:2]))"),\"label\":\"ha-test\"}" >/dev/null
curl -sf -H "$H" -X POST $A/ha/backup >/dev/null
HEXARCH_VERIFY_PASS="$PW" "$HX" verify-ha -a http://127.0.0.1:18091 -b http://127.0.0.1:18092 -user admin -switchover -out "$W/report.txt"

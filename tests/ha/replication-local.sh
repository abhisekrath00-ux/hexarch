#!/usr/bin/env bash
# Real two-node HA with REAL PostgreSQL streaming replication on one machine:
# two PG clusters (primary + hot standby), two hexarch processes, shared "disk" folders.
# Measures each failover phase (replication lag, promote, takeover, read-after-failover).
set -uo pipefail
PGBIN="${PGBIN:-/home/sandbox/.local/lib/python3.10/site-packages/pgserver/pginstall/bin}"
HX="${HX:-/tmp/hx}"
W="${W:-/tmp/ha-repl}"
PW='Ha-Passw0rd!2026x'
rm -rf "$W"; mkdir -p "$W"/{data-a,data-b,bays/bay01,bays/bay02,bays/bay03,mnt}
export PATH="$PGBIN:$PATH"
ms(){ python3 -c 'import time;print(int(time.time()*1000))'; }
T0=$(ms); step(){ echo "[+$(( $(ms) - T0 ))ms] $*"; }

initdb -A trust -E UTF8 --data-checksums -U postgres -D "$W/pga" >/dev/null 2>&1
cat >> "$W/pga/postgresql.conf" <<C
port=55433
listen_addresses='127.0.0.1'
unix_socket_directories='$W'
wal_level=replica
max_wal_senders=10
wal_keep_size=64MB
hot_standby=on
C
pg_ctl -D "$W/pga" -l "$W/pga.log" -w start >/dev/null
createdb -h 127.0.0.1 -p 55433 -U postgres hxcat
psql -h 127.0.0.1 -p 55433 -U postgres -qc "SELECT pg_create_physical_replication_slot('hxb', true)" postgres >/dev/null
step "primary PG up (55433)"

pg_basebackup -h 127.0.0.1 -p 55433 -U postgres -D "$W/pgb" -R -X stream -c fast >/dev/null 2>&1
echo "port=55434" >> "$W/pgb/postgresql.auto.conf"
printf "primary_slot_name='hxb'\n" >> "$W/pgb/postgresql.auto.conf"
pg_ctl -D "$W/pgb" -l "$W/pgb.log" -w start >/dev/null
step "replica PG up (55434), base backup done"

DBA="postgres://postgres@127.0.0.1:55433/hxcat?sslmode=disable"
DBB="postgres://postgres@127.0.0.1:55434/hxcat?sslmode=disable"
cat >"$W/a.json" <<J
{"node_id":"hx-a","role":"active","data_dir":"$W/data-a","database_url":"$DBA","listen":"127.0.0.1:18091","disk_globs":["$W/bays/bay*"],"allow_non_mountpoint":true,"no_tls":true,"peer_token":"t","node_settings":{"ha_peer_url":"http://127.0.0.1:18092"}}
J
cat >"$W/b.json" <<J
{"node_id":"hx-b","role":"standby","data_dir":"$W/data-b","database_url":"$DBB","listen":"127.0.0.1:18092","disk_globs":["$W/bays/bay*"],"allow_non_mountpoint":true,"no_tls":true,"peer_token":"t","node_settings":{"ha_peer_url":"http://127.0.0.1:18091","ha_fence_command":"true","ha_mount_command":"touch $W/mnt/mounted","ha_umount_command":"rm -f $W/mnt/mounted","ha_promote_command":"$PGBIN/pg_ctl -D $W/pgb -w -t 60 promote"}}
J
export HEXARCH_PASSWORD="$PW"
HEXARCH_CONFIG="$W/a.json" "$HX" user add admin admin >/dev/null
"$HX" serve --config "$W/a.json" >"$W/a.log" 2>&1 & PA=$!
"$HX" serve --config "$W/b.json" >"$W/b.log" 2>&1 & PB=$!
trap 'kill $PA $PB 2>/dev/null; pg_ctl -D "$W/pga" -m fast stop >/dev/null 2>&1; pg_ctl -D "$W/pgb" -m fast stop >/dev/null 2>&1' EXIT
for i in $(seq 1 30); do curl -sf 127.0.0.1:18091/api/v1/health >/dev/null && curl -sf 127.0.0.1:18092/api/v1/health >/dev/null && break; sleep 1; done
step "both hexarch up; B in recovery: $(psql -h 127.0.0.1 -p 55434 -U postgres -tc 'SELECT pg_is_in_recovery()' hxcat | tr -d ' ') (want t)"

A=http://127.0.0.1:18091/api/v1
T=$(curl -s -X POST $A/auth/login -H 'content-type: application/json' -d "{\"name\":\"admin\",\"password\":\"$PW\"}" | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
H="Authorization: Bearer $T"
RS=$(curl -s -H "X-HexArch-Peer: t" http://127.0.0.1:18092/api/v1/ha/peer-status)
echo "$RS" | grep -q '"replica":true' && step "peer-status: B reports replica=true" || { echo "FAIL: peer-status"; echo "$RS" | head -c 200; echo; }
PC=$(curl -s -H "$H" -X POST $A/ha/pair-check -H 'content-type: application/json' -d '{"peer":"http://127.0.0.1:18092"}')
echo "$PC" | python3 -c 'import sys,json;d=json.load(sys.stdin);print("pair-check: reachable=",d.get("reachable"),"streaming_to_peer=",d.get("streaming_to_peer"),"problems=",d.get("problems"))'
echo "$PC" | grep -q '"streaming_to_peer":true' || echo "FAIL: pair-check did not see streaming"
for d in 1 2 3; do curl -sf -H "$H" -X POST $A/disks/init -H 'content-type: application/json' -d "{\"path\":\"$W/bays/bay0$d\"}" >/dev/null; done
IDS=$(curl -s -H "$H" $A/disks | python3 -c 'import sys,json;print(json.dumps([d["disk_id"] for d in json.load(sys.stdin)]))')
curl -sf -H "$H" -X POST $A/sets -H 'content-type: application/json' -d "{\"profile\":\"P1\",\"disks\":$(python3 -c "import json;print(json.dumps(json.loads('$IDS')[:2]))"),\"label\":\"repl\"}" >/dev/null

head -c 1048576 /dev/urandom > "$W/payload.bin"
W0=$(ms)
curl -sf -H "$H" -X POST "$A/files?project=Repl&name=probe.bin" --data-binary @"$W/payload.bin" -H 'content-type: application/octet-stream' >/dev/null
W1=$(ms)
for i in $(seq 1 100); do
  N=$(psql -h 127.0.0.1 -p 55434 -U postgres -tc "SELECT count(*) FROM files WHERE name='probe.bin'" hxcat 2>/dev/null | tr -d ' ')
  [ "$N" = "1" ] && break; sleep 0.1
done
W2=$(ms)
step "file written on A in $((W1-W0))ms; visible in B catalog after $((W2-W1))ms (async replication lag = catalog RPO)"

TB=$(curl -s -X POST http://127.0.0.1:18092/api/v1/auth/login -H 'content-type: application/json' -d "{\"name\":\"admin\",\"password\":\"$PW\"}" | python3 -c 'import sys,json;print(json.load(sys.stdin).get("token",""))')
[ -n "$TB" ] && step "standby sign-in on the replica: ok" || echo "FAIL: standby sign-in on replica"

R0=$(ms)
curl -sf -H "$H" -X POST $A/ha/release >/dev/null
R1=$(ms)
HB="Authorization: Bearer $TB"
TC=$(curl -s -H "$HB" -X POST http://127.0.0.1:18092/api/v1/ha/takeover -H 'content-type: application/json' -d '{"confirm":"RELEASED"}')
R2=$(ms)
step "release $((R1-R0))ms; promote+mount+takeover $((R2-R1))ms; total failover $((R2-R0))ms"
echo "$TC" | head -c 300; echo
[ -f "$W/mnt/mounted" ] && step "mount hook ran" || echo "FAIL: mount hook did not run"
psql -h 127.0.0.1 -p 55434 -U postgres -tc 'SELECT pg_is_in_recovery()' hxcat | grep -q f && step "B catalog promoted (read-write)" || echo "FAIL: B still in recovery"
DL=$(psql -h 127.0.0.1 -p 55434 -U postgres -tAc "SELECT id FROM files WHERE name='probe.bin'" hxcat)
if [ -n "$DL" ]; then
  code=$(curl -s -H "$HB" -o "$W/dl.bin" -w '%{http_code}' "http://127.0.0.1:18092/api/v1/files/$DL/download")
  if [ "$code" = 200 ] && cmp -s "$W/payload.bin" "$W/dl.bin"; then step "probe.bin byte-identical on B via API (file RPO 0)"; else echo "FAIL: download code=$code or bytes differ"; fi
else echo "FAIL: probe.bin not in B catalog"; fi
"$HX" verify-audit --config "$W/b.json" 2>&1 | tail -1
# a write on the NEW active (B) before failback: must reach A through replication
head -c 65536 /dev/urandom > "$W/payload2.bin"
curl -sf -H "$HB" -X POST "http://127.0.0.1:18092/api/v1/files?project=Repl&name=probe2.bin" --data-binary @"$W/payload2.bin" -H 'content-type: application/octet-stream' >/dev/null && step "probe2.bin written on B (new active)"

# FAILBACK: server A returns. Rejoin A as a replica of B (pg_rewind), then one-click
# switchover from B back to A (the dashboard button calls the same endpoints).
F0=$(ms)
kill $PA 2>/dev/null; pg_ctl -D "$W/pga" -m fast stop >/dev/null 2>&1
psql -h 127.0.0.1 -p 55434 -U postgres -qc "SELECT pg_create_physical_replication_slot('hxa', true)" postgres >/dev/null 2>&1
if ! pg_rewind --target-pgdata="$W/pga" --source-server="host=127.0.0.1 port=55434 user=postgres dbname=postgres" >"$W/rewind.log" 2>&1; then
  echo "pg_rewind failed, falling back to a fresh base backup (the rejoin script does the same):"
  tail -2 "$W/rewind.log"
  rm -rf "$W/pga"
  pg_basebackup -h 127.0.0.1 -p 55434 -U postgres -D "$W/pga" -R -X stream -c fast >/dev/null 2>&1
fi
# rewind and base backup both copy the SOURCE's postgresql.auto.conf; reset this
# node's own port/conninfo/slot before starting
sed -i "/^port=/d;/^primary_conninfo/d;/^primary_slot_name/d" "$W/pga/postgresql.auto.conf"
cat >> "$W/pga/postgresql.auto.conf" <<C
port=55433
primary_conninfo='host=127.0.0.1 port=55434 user=postgres'
primary_slot_name='hxa'
C
touch "$W/pga/standby.signal"
pg_ctl -D "$W/pga" -l "$W/pga.log" -w start >/dev/null
cat >"$W/a.json" <<J
{"node_id":"hx-a","role":"active","data_dir":"$W/data-a","database_url":"$DBA","listen":"127.0.0.1:18091","disk_globs":["$W/bays/bay*"],"allow_non_mountpoint":true,"no_tls":true,"peer_token":"t","node_settings":{"ha_peer_url":"http://127.0.0.1:18092","ha_fence_command":"true","ha_mount_command":"touch $W/mnt/mounted","ha_umount_command":"rm -f $W/mnt/mounted","ha_promote_command":"$PGBIN/pg_ctl -D $W/pga -w -t 60 promote"}}
J
"$HX" serve --config "$W/a.json" >>"$W/a.log" 2>&1 & PA=$!
for i in $(seq 1 30); do curl -sf 127.0.0.1:18091/api/v1/health >/dev/null && break; sleep 1; done
F1=$(ms)
for i in $(seq 1 100); do
  N=$(psql -h 127.0.0.1 -p 55433 -U postgres -tAc "SELECT count(*) FROM files WHERE name='probe.bin'" hxcat 2>/dev/null)
  [ "$N" = "1" ] && break; sleep 0.2
done
for i in $(seq 1 100); do
  N2=$(psql -h 127.0.0.1 -p 55433 -U postgres -tAc "SELECT count(*) FROM files WHERE name='probe2.bin'" hxcat 2>/dev/null)
  [ "$N2" = "1" ] && break; sleep 0.2
done
[ "$N2" = "1" ] && step "probe2.bin replicated back to A (reverse replication ok)" || echo "FAIL: probe2.bin never reached A"
psql -h 127.0.0.1 -p 55433 -U postgres -tAc 'SELECT pg_is_in_recovery()' hxcat | grep -q t && step "A rejoined as replica of B (rejoin+catch-up in $((F1-F0))ms)" || echo "FAIL: A not a replica"
S0=$(ms)
curl -sf -H "$HB" -X POST http://127.0.0.1:18092/api/v1/ha/switchover >/dev/null || echo "FAIL: switchover call"
S1=$(ms)
step "one-click failback (release B + peer takeover A): $((S1-S0))ms"
MA=$(curl -s http://127.0.0.1:18091/api/v1/ha -H "Authorization: Bearer $T" | python3 -c 'import sys,json;print(json.load(sys.stdin)["mode"])' 2>/dev/null)
[ "$MA" = "active" ] && step "A is active again" || echo "FAIL: A mode=$MA"
DLA=$(psql -h 127.0.0.1 -p 55433 -U postgres -tAc "SELECT id FROM files WHERE name='probe.bin'" hxcat)
code=$(curl -s -H "Authorization: Bearer $T" -o "$W/dl2.bin" -w '%{http_code}' "http://127.0.0.1:18091/api/v1/files/$DLA/download")
{ [ "$code" = 200 ] && cmp -s "$W/payload.bin" "$W/dl2.bin"; } && step "probe.bin readable on A after failback" || echo "FAIL: read-back on A ($code)"
"$HX" verify-audit --config "$W/a.json" 2>&1 | tail -1
echo "REPLICATION-TEST-DONE"

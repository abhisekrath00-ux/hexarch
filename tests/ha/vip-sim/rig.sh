#!/bin/bash
# VIP check with a shimmed floating address: HexArch issues the real `ip` commands, an
# `ip` stand-in in PATH records them and steers a TCP proxy, so verify-ha's VIP checks
# run end to end. The address is simulated; a real address on a real NIC stays untested.
set -uo pipefail
PGBIN=${PGBIN:-$HOME/.local/lib/python3.10/site-packages/pgserver/pginstall/bin}
export PGBIN
export PGLIB="$(dirname "$PGBIN")/lib"
export PATH="$PGBIN:$PATH"
export LD_LIBRARY_PATH="$PGLIB"
S=/tmp/vipshim; W=$S/w; PW='Vip-Passw0rd!2026'; VIPPORT=18500
say(){ echo "[vipshim $(date +%H:%M:%S)] $*"; }
pkill -f "$W/pga" 2>/dev/null; pkill -f "$W/pgb" 2>/dev/null; pkill -f "vipshim/proxy.py" 2>/dev/null; pkill -f "/tmp/hx serve" 2>/dev/null; sleep 1
rm -rf $W $S/a $S/b $S/target $S/ip.log $S/vip.log; mkdir -p $W/bays/bay01 $W/bays/bay02 $S/a $S/b
for n in a b; do
  tgt=$([ $n = a ] && echo "127.0.0.1:18691" || echo "127.0.0.1:18692")
  sed "s/__NODE__/$n/; s/__TARGET__/$tgt/" $S/ip.template > $S/$n/ip; chmod +x $S/$n/ip
done
: > $S/target
initdb -A trust -E UTF8 --data-checksums -U postgres -D $W/pga >/dev/null 2>&1 || { say "initdb failed"; exit 1; }
cat >> $W/pga/postgresql.conf <<C
port=55843
listen_addresses='127.0.0.1'
unix_socket_directories='$W'
wal_level=replica
max_wal_senders=10
wal_keep_size=64MB
hot_standby=on
C
pg_ctl -D $W/pga -l $W/pga.log -w start >/dev/null || { say "pg a failed"; exit 1; }
createdb -h 127.0.0.1 -p 55843 -U postgres hxcat
psql -h 127.0.0.1 -p 55843 -U postgres -qc "SELECT pg_create_physical_replication_slot('hxb', true)" postgres >/dev/null
pg_basebackup -h 127.0.0.1 -p 55843 -U postgres -D $W/pgb -R -X stream -c fast >/dev/null 2>&1
echo "port=55844" >> $W/pgb/postgresql.auto.conf
echo "primary_slot_name='hxb'" >> $W/pgb/postgresql.auto.conf
pg_ctl -D $W/pgb -l $W/pgb.log -w start >/dev/null || { say "pg b failed"; exit 1; }
say "PostgreSQL pair up (primary 55843, standby 55844)"
cat > $W/a.json <<J
{"node_id":"vip-a","role":"active","data_dir":"$W/data-a","database_url":"postgres://postgres@127.0.0.1:55843/hxcat?sslmode=disable","listen":"127.0.0.1:18691","disk_globs":["$W/bays/bay*"],"allow_non_mountpoint":true,"no_tls":true,"peer_token":"viptoken","node_settings":{"ha_peer_url":"http://127.0.0.1:18692","ha_vip_cidr":"127.0.0.1/32","ha_vip_iface":"veth0","ha_fence_command":"true","ha_mount_command":"true","ha_umount_command":"true","ha_promote_command":"$PGBIN/pg_ctl -D $W/pga -w -t 60 promote"}}
J
cat > $W/b.json <<J
{"node_id":"vip-b","role":"standby","data_dir":"$W/data-b","database_url":"postgres://postgres@127.0.0.1:55844/hxcat?sslmode=disable","listen":"127.0.0.1:18692","disk_globs":["$W/bays/bay*"],"allow_non_mountpoint":true,"no_tls":true,"peer_token":"viptoken","node_settings":{"ha_peer_url":"http://127.0.0.1:18691","ha_vip_cidr":"127.0.0.1/32","ha_vip_iface":"veth0","ha_fence_command":"true","ha_mount_command":"true","ha_umount_command":"true","ha_promote_command":"$PGBIN/pg_ctl -D $W/pgb -w -t 60 promote"}}
J
echo "127.0.0.1:18691" > $S/target
setsid nohup python3 $S/proxy.py >> $S/proxy.log 2>&1 < /dev/null &
sleep 1
export HEXARCH_PASSWORD="$PW"
HEXARCH_CONFIG=$W/a.json /tmp/hx user add admin admin >/dev/null 2>&1
PATH=$S/a:$PATH HEXARCH_CONFIG=$W/a.json /tmp/hx serve >> $W/a.log 2>&1 &
PATH=$S/b:$PATH HEXARCH_CONFIG=$W/b.json /tmp/hx serve >> $W/b.log 2>&1 &
A=http://127.0.0.1:18691; B=http://127.0.0.1:18692
for i in $(seq 1 60); do curl -sf $A/api/v1/health >/dev/null && curl -sf $B/api/v1/health >/dev/null && break; sleep 0.5; done
say "nodes up: $(curl -s $A/api/v1/health | head -c 40)"
T=$(curl -s -X POST $A/api/v1/auth/login -H 'content-type: application/json' -d "{\"name\":\"admin\",\"password\":\"$PW\"}" | python3 -c 'import sys,json;print(json.load(sys.stdin).get("token",""))')
H="Authorization: Bearer $T"
for d in 1 2; do curl -sf -H "$H" -X POST $A/api/v1/disks/init -H 'content-type: application/json' -d "{\"path\":\"$W/bays/bay0$d\"}" >/dev/null; done
IDS=$(curl -s -H "$H" $A/api/v1/disks | python3 -c 'import sys,json;print(json.dumps([d["disk_id"] for d in json.load(sys.stdin)]))')
curl -s -H "$H" -X POST $A/api/v1/sets -H 'content-type: application/json' -d "{\"profile\":\"P1\",\"disks\":$IDS,\"label\":\"vip\"}" | head -c 90; echo
say "ip commands seen so far: $(wc -l < $S/ip.log 2>/dev/null || echo 0); VIP answers: $(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:$VIPPORT/api/v1/health)"
export HEXARCH_VERIFY_PASS="$PW"
/tmp/hx verify-ha -a $A -b $B -vip http://127.0.0.1:$VIPPORT -user admin -switchover -out /tmp/vip-report.txt
echo "VERIFY-EXIT=$?"
say "VIP events:"; cat $S/vip.log 2>/dev/null | tail -6

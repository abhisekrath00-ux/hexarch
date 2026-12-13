#!/usr/bin/env bash
# Failover under load: several writers upload continuously while the active node hands
# over, then every acknowledged file is downloaded again and compared byte for byte.
# Works against any pair of real nodes (two VMs, two laptops, two servers):
#
#   HEXARCH_PASS='admin password' tests/ha/failover-under-load.sh \
#     -a https://hx-a:8443 -b https://hx-b:8443 [-switchover] [-writers 4] [-files 8] [-size 2]
#
#   -switchover  trigger a planned switchover in the middle of the load (default: on)
#   -vip URL     also run every write through the floating address instead of the active node
#
# Exit status 0 only when every acknowledged file came back identical.
set -uo pipefail
A=""; B=""; VIP=""; USER="admin"; SW=1; WRITERS=4; FILES=8; SIZE_MB=2
while [ $# -gt 0 ]; do case "$1" in
  -a) A="$2"; shift;; -b) B="$2"; shift;; -vip) VIP="$2"; shift;; -user) USER="$2"; shift;;
  -no-switchover) SW=0;; -writers) WRITERS="$2"; shift;; -files) FILES="$2"; shift;; -size) SIZE_MB="$2"; shift;;
  -h|--help) sed -n '2,13p' "$0"; exit 0;;
  *) echo "unknown option $1"; exit 2;;
esac; shift; done
[ -n "$A" ] && [ -n "$B" ] || { echo "need -a and -b"; exit 2; }
PW="${HEXARCH_PASS:-}"; [ -n "$PW" ] || { printf 'admin password: '; read -rs PW; echo; }
W="$(mktemp -d)"; trap 'rm -rf "$W"' EXIT
active(){ for u in "$A" "$B"; do [ "$(curl -sk -o /dev/null -w '%{http_code}' "$u/api/v1/ready")" = 200 ] && { echo "$u"; return; }; done; }
tok(){ curl -sk -X POST "$1/api/v1/auth/login" -H 'content-type: application/json' \
        -d "{\"name\":\"$USER\",\"password\":\"$PW\"}" | python3 -c 'import sys,json;print(json.load(sys.stdin).get("token",""))' 2>/dev/null; }
target(){ if [ -n "$VIP" ]; then echo "$VIP"; else active; fi; }
U=$(active); [ -n "$U" ] || { echo "no node answers /ready; is the pair up?"; exit 1; }
echo "active node: $U  writers: $WRITERS  files per writer: $FILES  size: ${SIZE_MB} MB  switchover: $SW"
for i in $(seq 1 "$WRITERS"); do head -c $((SIZE_MB*1024*1024)) /dev/urandom > "$W/p$i.bin"; done
: > "$W/ok.txt"; : > "$W/fail.txt"
worker(){ local n=$1 i=0 got
  while [ "$i" -lt "$FILES" ]; do
    i=$((i+1)); got=0
    for try in 1 2 3 4 5 6 7 8; do
      local u; u=$(target); [ -n "$u" ] || { sleep 1; continue; }
      local t; t=$(tok "$u"); [ -n "$t" ] || { sleep 1; continue; }
      local name="load-$(date +%s%N)-$n-$i.bin"
      local code; code=$(curl -sk -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $t" \
        -X POST "$u/api/v1/files?project=LoadTest&name=$name" --data-binary @"$W/p$n.bin" -H 'content-type: application/octet-stream')
      case "$code" in 200|201) echo "$name $n" >> "$W/ok.txt"; got=1; break;; esac
      sleep 1
    done
    [ "$got" = 1 ] || echo fail >> "$W/fail.txt"
  done
}
( for n in $(seq 1 "$WRITERS"); do worker "$n" & done; wait ) &
LOAD=$!
if [ "$SW" = 1 ]; then
  sleep 5
  T=$(tok "$(active)"); echo "switchover: http $(curl -sk -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $T" -X POST "$(active)/api/v1/ha/switchover")"
fi
wait $LOAD 2>/dev/null
ACK=$(wc -l < "$W/ok.txt"); FAILS=$(wc -l < "$W/fail.txt")
echo "acknowledged writes: $ACK   writes that never landed after retries: $FAILS"
U=$(active); T=$(tok "$U"); H="Authorization: Bearer $T"
GOOD=0; BAD=0
while read -r name n; do
  id=$(curl -sk -H "$H" "$U/api/v1/search?q=$name" | python3 -c "
import sys,json
d=json.load(sys.stdin); n='$name'
for f in d.get('files',[]):
    if f.get('logical','').endswith(n): print(f['id']); break")
  if [ -z "$id" ]; then echo "MISSING from catalog: $name"; BAD=$((BAD+1)); continue; fi
  curl -sk -H "$H" -o "$W/dl.bin" "$U/api/v1/files/$id/download"
  if cmp -s "$W/p$n.bin" "$W/dl.bin"; then GOOD=$((GOOD+1)); else echo "BYTES DIFFER: $name"; BAD=$((BAD+1)); fi
done < "$W/ok.txt"
echo "verified byte-identical: $GOOD / $ACK   problems: $BAD"
echo "final active node: $U"
[ "$BAD" = 0 ] && [ "$ACK" -gt 0 ] && { echo "RESULT: PASS"; exit 0; }
echo "RESULT: FAIL"; exit 1

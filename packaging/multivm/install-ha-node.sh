#!/usr/bin/env bash
# Install one HexArch HA node inside a fresh Debian/Ubuntu VM (see docs/PROXMOX-HA.md).
# Run as root from the unpacked release folder. Example (standby):
#   HEXARCH_ADMIN_PASS='...' ./packaging/multivm/install-ha-node.sh --role standby --node-id hx-b \
#     --vip 192.168.10.50/24 --vip-iface eth0 --peer https://192.168.10.11:8443 \
#     --fence 'ssh -i /root/.ssh/hexarch-fence root@192.168.10.2 qm stop 101 --skiplock'
# Options: --role active|standby (required) --node-id NAME (required) --vip CIDR --vip-iface IFACE
#          --peer URL --fence 'COMMAND' --disks GLOB --no-start
# The admin password comes from HEXARCH_ADMIN_PASS (never on the command line).
set -euo pipefail
ROLE=""; NODE=""; VIP=""; IFACE=""; PEER=""; FENCE=""; DISKS="/srv/hexarch/disks/*"; START=1
while [ $# -gt 0 ]; do case "$1" in
  --role) ROLE="$2"; shift;; --node-id) NODE="$2"; shift;; --vip) VIP="$2"; shift;;
  --vip-iface) IFACE="$2"; shift;; --peer) PEER="$2"; shift;; --fence) FENCE="$2"; shift;;
  --disks) DISKS="$2"; shift;; --no-start) START=0;;
  -h|--help) sed -n 2,10p "$0"; exit 0;; *) echo "unknown option $1" >&2; exit 2;; esac; shift; done
[ "$ROLE" = active ] || [ "$ROLE" = standby ] || { echo "--role active|standby is required" >&2; exit 2; }
[ -n "$NODE" ] || { echo "--node-id is required" >&2; exit 2; }
[ "$(id -u)" -eq 0 ] || { echo "run as root" >&2; exit 1; }
HERE="$(cd "$(dirname "$0")" && pwd)"
# release tarballs carry this folder as ./multivm; in the source tree it is packaging/multivm
if [ -x "$HERE/../hexarch" ]; then ROOT="$(cd "$HERE/.." && pwd)"; else ROOT="$(cd "$HERE/../.." && pwd)"; fi
[ -x "$ROOT/hexarch" ] || { echo "hexarch binary not found next to packaging/; run from the unpacked release folder" >&2; exit 1; }
CONF=/etc/hexarch/config.json

echo "== 1/6 base install (PostgreSQL local, systemd) =="
"$ROOT/install.sh" --yes --no-start --disks "$DISKS" --host "$NODE"

echo "== 2/6 HA mount helper =="
install -m 0755 "$HERE/ha-disks.sh" /usr/local/lib/hexarch/ha-disks.sh 2>/dev/null || { mkdir -p /usr/local/lib/hexarch; install -m 0755 "$HERE/ha-disks.sh" /usr/local/lib/hexarch/ha-disks.sh; }
install -m 0755 "$HERE/ha-check.sh" /usr/local/lib/hexarch/ha-check.sh
if [ ! -f /etc/hexarch/ha-disks.map ]; then
  cat > /etc/hexarch/ha-disks.map <<'MAP'
# One "device mountpoint" pair per line. Use /dev/disk/by-path/... or /dev/disk/by-id/... names,
# never /dev/sdX. These disks are mounted ONLY by HexArch at takeover (ha_mount_command).
# /dev/disk/by-path/pci-0000:03:00.0-sas-phy0-lun-0  /srv/hexarch/disks/bay01
MAP
  echo "   wrote /etc/hexarch/ha-disks.map - EDIT IT with your real device paths"
fi

echo "== 3/6 node identity and role =="
command -v jq >/dev/null || { apt-get update -qq && apt-get install -y -qq jq; }
tmp=$(mktemp)
jq --arg n "$NODE" --arg r "$ROLE" '.node_id=$n | .role=$r' "$CONF" > "$tmp" && cat "$tmp" > "$CONF" && rm -f "$tmp"
HX="hexarch"; command -v hexarch >/dev/null || HX="/usr/local/bin/hexarch"
# read back what jq wrote before anything depends on it
"$HX" config-check --config "$CONF" || { echo "[FAIL] $CONF does not load after the node identity edit (lines above); fix it and run again" >&2; exit 1; }

echo "== 4/6 HA settings =="
HX="hexarch"; command -v hexarch >/dev/null || HX="/usr/local/bin/hexarch"
setkv(){ HEXARCH_CONFIG="$CONF" "$HX" setting set "$1" "$2" >/dev/null && echo "   $1 = $2"; }
setkv ha_mount_command "/usr/local/lib/hexarch/ha-disks.sh mount"
setkv ha_umount_command "/usr/local/lib/hexarch/ha-disks.sh umount"
[ -n "$VIP" ]   && setkv ha_vip_cidr "$VIP"
[ -n "$IFACE" ] && setkv ha_vip_iface "$IFACE"
[ -n "$PEER" ]  && setkv ha_peer_url "$PEER"
if [ "$ROLE" = standby ]; then
  if [ -n "$FENCE" ]; then setkv ha_fence_command "$FENCE"
  else echo "   WARNING: no --fence given: automatic failover will refuse to run (manual takeover still works)"; fi
  [ -n "$PEER" ] || echo "   WARNING: no --peer URL given: the standby cannot watch the active node"
fi

echo "== 5/6 administrator =="
if [ -n "${HEXARCH_ADMIN_PASS:-}" ]; then
  HEXARCH_CONFIG="$CONF" HEXARCH_PASSWORD="$HEXARCH_ADMIN_PASS" "$HX" user add admin admin >/dev/null \
    && echo "   admin created" || echo "   admin already exists (kept)"
else
  echo "   HEXARCH_ADMIN_PASS not set: create the admin later with: hexarch user add admin admin"
fi

echo "== 6/6 start =="
if [ "$START" = 1 ] && command -v systemctl >/dev/null; then
  systemctl enable --now hexarch && systemctl --no-pager --full status hexarch | head -3 || true
  sleep 2
  "$HX" install-check --config "$CONF" || { echo "[FAIL] install-check reported problems above: this node is NOT ready" >&2; exit 1; }
else echo "   not started (--no-start): systemctl enable --now hexarch"; fi

cat <<DONE

Done. Next on this node:
  - edit /etc/hexarch/ha-disks.map with the real disk device paths
  - on the standby only: set up and TEST the fence command by hand once
On the active node: open the web page, scan + init the disks, create sets, then run:
  hexarch verify-ha -a https://<A>:8443 -b https://<B>:8443 -vip https://<VIP>:8443 -user admin -switchover
DONE

#!/usr/bin/env bash
# HexArch one-script deployment: verify, test, install dependencies, deploy. Stops at the first failure.
#
#   sudo ./deploy.sh [--package hexarch-X-linux-amd64.tar.gz] [--yes] [--keep-ip | --interface IF --ip A.B.C.D/NN --gateway GW]
#                    [--monitoring] [--ntp-server] [--disks DIR] [--ha]
# Stages:
#   1 integrity  signature and checksum of the release package (when --package and SHA256SUMS are given)
#   2 preflight  OS, memory, space, ports, Docker, disks (container/hexarch-setup.sh --check; warnings do not stop, missing items are fixed in stage 4)
#   3 self-test  ./hexarch selftest: 3 disks, 3-copy set, writes, reads, checksums, catalog backup and rebuild on THIS machine
#   4 deploy     installs missing dependencies (Docker from ./docker-offline or the distro) and starts the stack
#   5 verify     waits for the service to be healthy and checks /api/v1/ready
set -uo pipefail
cd "$(dirname "$0")"
PKG=""; SETUP_ARGS=(); HA=0
while [ $# -gt 0 ]; do
  case "$1" in
    --package) PKG="$2"; shift;;
    --ha) HA=1;;
    -h|--help) sed -n 2,12p "$0"; exit 0;;
    --interface|--ip|--gateway|--dns|--disks) SETUP_ARGS+=("$1" "$2"); shift;;
    *) SETUP_ARGS+=("$1");;
  esac; shift
done
stage() { printf '\n######## %s\n' "$*"; }
stop()  { printf '\nDEPLOYMENT STOPPED at stage "%s": %s\nNothing after this stage was run.\n' "$1" "$2"; exit 1; }
HEX=./hexarch; [ -x "$HEX" ] || HEX=../hexarch; [ -x "$HEX" ] || HEX=$(command -v hexarch || true)
[ -x "${HEX:-}" ] || stop prerequisites "the hexarch binary was not found next to deploy.sh"

stage "1/5 integrity"
if [ -n "$PKG" ]; then
  "$HEX" upgrade -package "$PKG" -verify-only || stop integrity "signature or checksum of $PKG is wrong. Do not install it."
else
  echo "  no --package given: skipped (use it when you installed from a downloaded archive)"
fi

stage "2/5 preflight"
if [ -x container/hexarch-setup.sh ]; then
  container/hexarch-setup.sh --check "${SETUP_ARGS[@]}" || echo "  (missing items are installed in stage 4)"
fi

stage "3/5 self-test"
"$HEX" selftest || stop self-test "the self-test failed on this machine. Fix it first, or send 'hexarch diagnose' output to support."

stage "4/5 deploy"
[ -x container/hexarch-setup.sh ] || stop deploy "container/hexarch-setup.sh is missing from this package"
FILES=""
container/hexarch-setup.sh --yes "${SETUP_ARGS[@]}" || stop deploy "setup failed, see the messages above"
if [ "$HA" = 1 ]; then
  echo "  HA add-on: run on each node: (cd container && docker compose -f docker-compose.yml -f docker-compose.ha.yml up -d), then set ha_vip_cidr, ha_vip_iface, ha_peer_url (docs/HA-VIP.md)"
fi

stage "5/5 verify"
host=$(grep -s '^HEXARCH_PUBLIC_HOST=' container/.env | cut -d= -f2); port=$(grep -s '^HEXARCH_HTTPS_PORT=' container/.env | cut -d= -f2)
url="https://${host:-127.0.0.1}:${port:-8443}/api/v1/ready"
for i in $(seq 1 30); do
  if curl -ksf "$url" >/dev/null 2>&1; then echo "  [ ok ] $url answers ready"; echo; echo "DEPLOYED. Open https://${host:-127.0.0.1}:${port:-8443} and create the administrator."; exit 0; fi
  sleep 2
done
stop verify "the service did not answer ready at $url within 60 seconds (docker compose logs hexarch)"

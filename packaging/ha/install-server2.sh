#!/usr/bin/env bash
# HexArch HA - SERVER 2 (standby). One command on a fresh Debian 12 machine:
#   sudo bash install-server2.sh
# or without prompts:
#   sudo MY_IP=192.168.10.12 PRIMARY_IP=192.168.10.11 VIP_CIDR=192.168.10.50/24 VIP_IFACE=eth0 \
#        HEXARCH_REPL_PASS='...' HEXARCH_PEER_TOKEN='...' bash install-server2.sh
# Installs Docker (offline bundle first, apt second), copies server 1's catalog with
# pg_basebackup, starts PostgreSQL as a hot standby and the HexArch container in
# standby mode. The admin password is the one you set on server 1 (it arrives
# through replication).
set -euo pipefail
D=/opt/hexarch
say(){ printf '\n== %s ==\n' "$*"; }
need(){ [ -n "${!1:-}" ] || { echo "missing: $1"; exit 1; }; }

[ "$(id -u)" = 0 ] || { echo "run as root (sudo bash install-server2.sh)"; exit 1; }

say "HexArch HA - server 2 (standby)"
MY_IP="${MY_IP:-}"; PRIMARY_IP="${PRIMARY_IP:-}"; VIP_CIDR="${VIP_CIDR:-}"; VIP_IFACE="${VIP_IFACE:-}"
[ -n "$MY_IP" ] || { ip -4 -o addr show scope global | awk '{print $2, $4}'; read -rp "This server's IP: " MY_IP; }
[ -n "$PRIMARY_IP" ] || read -rp "Server 1 (primary) IP: " PRIMARY_IP
[ -n "$VIP_CIDR" ] || read -rp "Floating address for the app (same as on server 1, e.g. 192.168.10.50/24): " VIP_CIDR
[ -n "$VIP_IFACE" ] || VIP_IFACE="$(ip -4 -o route get 1.1.1.1 2>/dev/null | sed -n 's/.*dev \([^ ]*\).*/\1/p' | head -1)"
[ -n "$VIP_IFACE" ] || read -rp "Network interface for the floating address: " VIP_IFACE
if [ -z "${HEXARCH_REPL_PASS:-}" ]; then read -rsp "Replication password (printed by install-server1.sh): " HEXARCH_REPL_PASS; echo; fi
if [ -z "${HEXARCH_PEER_TOKEN:-}" ]; then read -rsp "Peer token (printed by install-server1.sh): " HEXARCH_PEER_TOKEN; echo; fi
if [ -z "${HEXARCH_DB_PASS:-}" ]; then read -rsp "Database password (printed by install-server1.sh): " HEXARCH_DB_PASS; echo; fi
need MY_IP; need PRIMARY_IP; need VIP_CIDR; need VIP_IFACE; need HEXARCH_REPL_PASS; need HEXARCH_PEER_TOKEN; need HEXARCH_DB_PASS
DB_PASS="$HEXARCH_DB_PASS"

say "Docker"
if ! command -v docker >/dev/null 2>&1; then
  if ls /opt/hexarch-offline/debs/*.deb >/dev/null 2>&1; then
    dpkg -i /opt/hexarch-offline/debs/*.deb || apt-get -f install -y
  else
    apt-get update && apt-get install -y docker.io docker-compose-v2
  fi
fi
systemctl enable --now docker
docker compose version >/dev/null

say "Images"
VER="${HEXARCH_VERSION:-1.23.0}"
REPO="${HEXARCH_REPO:-https://github.com/abhisekrath00-ux/hexarch}"
have_hexarch(){ docker images --format '{{.Repository}}:{{.Tag}}' | grep -q '^hexarch:'; }
load_image_tar(){ case "$1" in *.gz) gunzip -c "$1" | docker load;; *) docker load -i "$1";; esac; }
if ls /opt/hexarch-offline/images/*.tar* >/dev/null 2>&1; then
  for t in /opt/hexarch-offline/images/*.tar*; do load_image_tar "$t"; done
else
  docker pull postgres:16-alpine
  docker pull opensearchproject/opensearch:2.17.1
  docker pull cturra/chrony:latest
  if ! have_hexarch; then
    if [ -n "${HEXARCH_IMAGE_URL:-}" ]; then
      echo "downloading the HexArch image: $HEXARCH_IMAGE_URL"
      curl -fL --retry 3 "$HEXARCH_IMAGE_URL" -o /tmp/hexarch-image.tar || { echo "image download failed: $HEXARCH_IMAGE_URL"; exit 1; }
      load_image_tar /tmp/hexarch-image.tar
    else
      echo "building the HexArch image on this server from the public source at v$VER (a few minutes, once)"
      command -v git >/dev/null 2>&1 || { apt-get update -qq && apt-get install -y git; }
      rm -rf /tmp/hexarch-src
      git clone -q --depth 1 --branch "v$VER" "$REPO" /tmp/hexarch-src || git clone -q --depth 1 "$REPO" /tmp/hexarch-src \
        || { echo "cannot fetch the source from $REPO"; exit 1; }
      docker build -q -f /tmp/hexarch-src/container/Dockerfile -t "hexarch:$VER" /tmp/hexarch-src \
        || { echo "image build failed (see the output above)"; exit 1; }
    fi
  fi
fi
have_hexarch || { echo "no hexarch image available: set HEXARCH_IMAGE_URL to a docker-save tarball, or copy the offline bundle to /opt/hexarch-offline"; exit 1; }
HEXARCH_IMAGE="$(docker images --format '{{.Repository}}:{{.Tag}}' | grep '^hexarch:' | sort -V | tail -1)"

say "Layout"
mkdir -p "$D"/pg-conf /srv/hexarch/disks
chmod 700 "$D"
cat > "$D/pg-conf/pg_hba.conf" <<EOF
local   all           all                                  trust
host    all           all           127.0.0.1/32           scram-sha-256
host    all           hexarch       172.16.0.0/12          scram-sha-256
host    all           hexarch       ${MY_IP}/32            scram-sha-256
host    replication   hexarch_repl  ${PRIMARY_IP}/32       scram-sha-256
host    replication   hexarch_repl  ${MY_IP}/32            scram-sha-256
EOF
cat > "$D/ha-disks.map" <<'EOF'
# bay  device   (same JBOD bays as server 1; find devices with: ls -l /dev/disk/by-path/)
#bay01  /dev/disk/by-path/pci-0000:00:00.0-scsi-0:0:0:0
EOF
chmod 600 "$D/pg-conf/pg_hba.conf"

# escape a value before it goes into the JSON config below
hx_esc(){ printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/\t/\\t/g'; }
say "HexArch config (standby)"
cat > "$D/config.json" <<EOF
{
  "node_id": "server2",
  "role": "standby",
  "data_dir": "/var/lib/hexarch",
  "listen": ":8443",
  "public_host": "$(hx_esc "${VIP_CIDR%/*}")",
  "disk_globs": ["/srv/hexarch/disks/*"],
  "allow_non_mountpoint": false,
  "peer_token": "$(hx_esc "${HEXARCH_PEER_TOKEN}")",
  "node_settings": {
    "ha_peer_url": "https://$(hx_esc "${PRIMARY_IP}"):8443",
    "ha_vip_cidr": "$(hx_esc "${VIP_CIDR}")",
    "ha_vip_iface": "$(hx_esc "${VIP_IFACE}")",
    "ha_mount_command": "hexarch-ha-disks mount",
    "ha_umount_command": "hexarch-ha-disks umount",
    "ha_promote_command": "docker exec -u postgres hexarch-db-1 pg_ctl -D /var/lib/postgresql/data promote -w -t 60",
    "ha_fence_command": ""
  }
}
EOF
chmod 600 "$D/config.json"
if command -v jq >/dev/null 2>&1; then
  jq -e . "$D/config.json" >/dev/null || { echo "[FAIL] $D/config.json is not valid JSON: a value contains a quote or backslash; fix it and run again" >&2; exit 1; }
fi

# same compose as server 1 minus the first-boot SQL; the catalog arrives by base backup
cat > "$D/docker-compose.yml" <<EOF
name: hexarch
services:
  db:
    image: postgres:16-alpine
    container_name: hexarch-db-1
    restart: unless-stopped
    environment:
      POSTGRES_USER: hexarch
      POSTGRES_PASSWORD: ${HEXARCH_DB_PASS}
      POSTGRES_DB: hexarch
    volumes:
      - pgdata:/var/lib/postgresql/data
      - $D/pg-conf/pg_hba.conf:/etc/hexarch-pg/pg_hba.conf:ro
    ports:
      - ${MY_IP}:5432:5432
      - 127.0.0.1:5432:5432
    shm_size: 256mb
    command:
      - postgres
      - -c
      - hba_file=/etc/hexarch-pg/pg_hba.conf
      - -c
      - wal_log_hints=on
      - -c
      - max_wal_senders=10
      - -c
      - wal_keep_size=1GB
      - -c
      - hot_standby=on
      - -c
      - max_connections=200
      - -c
      - shared_buffers=512MB

  opensearch:
    image: opensearchproject/opensearch:2.17.1
    restart: unless-stopped
    environment:
      discovery.type: single-node
      DISABLE_SECURITY_PLUGIN: "true"
      DISABLE_INSTALL_DEMO_CONFIG: "true"
      OPENSEARCH_JAVA_OPTS: "-Xms1g -Xmx1g"
      bootstrap.memory_lock: "false"
      cluster.routing.allocation.disk.threshold_enabled: "false"
    ulimits:
      nofile: {soft: 65536, hard: 65536}
    volumes:
      - searchdata:/usr/share/opensearch/data
    ports:
      - 127.0.0.1:9200:9200

  chrony:
    image: cturra/chrony:latest
    restart: unless-stopped
    cap_add: [SYS_TIME]
    environment:
      NTP_SERVERS: "${HEXARCH_NTP_UPSTREAM:-}"
      LOG_LEVEL: "0"

  hexarch:
    image: ${HEXARCH_IMAGE}
    container_name: hexarch-app-1
    restart: unless-stopped
    depends_on:
      db:
        condition: service_started
    user: "0:0"
    privileged: true
    network_mode: host
    environment:
      HEXARCH_CONFIG: /etc/hexarch/config.json
      HEXARCH_DATABASE_URL: postgres://hexarch:${HEXARCH_DB_PASS}@127.0.0.1:5432/hexarch
      HEXARCH_CONTAINER: "1"
      HEXARCH_OPENSEARCH_URL: http://127.0.0.1:9200
    volumes:
      - state:/var/lib/hexarch
      - $D/config.json:/etc/hexarch/config.json:ro
      - $D/ha-disks.map:/etc/hexarch/ha-disks.map:ro
      - /srv/hexarch/disks:/srv/hexarch/disks:rshared
      - /dev:/dev
    stop_grace_period: 60s

volumes:
  pgdata:
  state:
  searchdata:
EOF
chmod 600 "$D/docker-compose.yml"

say "Copy the catalog from server 1 (pg_basebackup)"
for i in $(seq 1 30); do docker run --rm postgres:16-alpine pg_isready -h "$PRIMARY_IP" -p 5432 -U hexarch_repl >/dev/null 2>&1 && break; sleep 2; done
docker run --rm postgres:16-alpine pg_isready -h "$PRIMARY_IP" -p 5432 -U hexarch_repl || { echo "server 1 database not reachable at $PRIMARY_IP:5432 (run install-server1.sh first, check the firewall)"; exit 1; }
docker volume create hexarch_pgdata >/dev/null
docker run --rm -e PGPASSWORD="$HEXARCH_REPL_PASS" -v hexarch_pgdata:/var/lib/postgresql/data postgres:16-alpine sh -c '
  set -e
  rm -rf /var/lib/postgresql/data/* /var/lib/postgresql/data/.[!.]* 2>/dev/null || true
  pg_basebackup -h '"$PRIMARY_IP"' -p 5432 -U hexarch_repl -D /var/lib/postgresql/data -R -X stream -c fast -S hexarch_s2
  # base backup copies server 1 settings; this node keeps its own hba file and name
  sed -i "/^primary_conninfo/ { s/ application_name=[^ ]*//g; s/\\x27\$/ application_name=hexarch_s2\\x27/ }" /var/lib/postgresql/data/postgresql.auto.conf || true
'
docker run --rm -v hexarch_pgdata:/var/lib/postgresql/data postgres:16-alpine sh -c 'chmod 0700 /var/lib/postgresql/data && chown -R 70:70 /var/lib/postgresql/data'

say "Start (standby)"
docker compose -f "$D/docker-compose.yml" up -d
for i in $(seq 1 60); do
  R="$(docker exec hexarch-db-1 psql -U hexarch -tAc 'SELECT pg_is_in_recovery()' 2>/dev/null || true)"
  [ "$R" = "t" ] && break; sleep 2
done
[ "$R" = "t" ] || { echo "database did not come up as a replica: docker logs hexarch-db-1"; exit 1; }
for i in $(seq 1 60); do docker exec hexarch-app-1 hexarch config-check --config /etc/hexarch/config.json >/dev/null 2>&1 && break; sleep 2; done
docker exec hexarch-app-1 hexarch config-check --config /etc/hexarch/config.json || { echo "[FAIL] the app cannot load /etc/hexarch/config.json (lines above); fix the config and run: docker compose -f $D/docker-compose.yml up -d" >&2; exit 1; }
for i in $(seq 1 30); do curl -sk https://127.0.0.1:8443/api/v1/health >/dev/null 2>&1 && break; sleep 2; done

say "Server 2 ready (standby)"
echo "Catalog: hot replica of $PRIMARY_IP (streaming)."
echo "Sign in with the SAME admin password you set on server 1."
echo "Users open the app at the floating address: https://${VIP_CIDR%/*}"
echo
echo "Back on server 1: open the dashboard -> High availability -> Add second node,"
echo "enter $MY_IP, and run the checks. One-click failover and failback live on that page."

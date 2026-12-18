#!/usr/bin/env bash
# HexArch HA - SERVER 1 (primary). One command on a fresh Debian 12 machine:
#   sudo bash install-server1.sh
# or without prompts:
#   sudo MY_IP=192.168.10.11 PEER_IP=192.168.10.12 VIP_CIDR=192.168.10.50/24 VIP_IFACE=eth0 \
#        HEXARCH_ADMIN_PASS='...' HEXARCH_REPL_PASS='...' bash install-server1.sh
# Installs Docker (offline bundle first, apt second), loads the images, starts
# PostgreSQL (primary), OpenSearch, chrony and the HexArch container, and prepares
# streaming replication for server 2. Then run install-server2.sh on server 2.
set -euo pipefail
D=/opt/hexarch
say(){ printf '\n== %s ==\n' "$*"; }
need(){ [ -n "${!1:-}" ] || { echo "missing: $1"; exit 1; }; }

[ "$(id -u)" = 0 ] || { echo "run as root (sudo bash install-server1.sh)"; exit 1; }

say "HexArch HA - server 1 (primary)"
MY_IP="${MY_IP:-}"; PEER_IP="${PEER_IP:-}"; VIP_CIDR="${VIP_CIDR:-}"; VIP_IFACE="${VIP_IFACE:-}"
[ -n "$MY_IP" ] || { ip -4 -o addr show scope global | awk '{print $2, $4}'; read -rp "This server's IP: " MY_IP; }
[ -n "$PEER_IP" ] || read -rp "Server 2 IP: " PEER_IP
[ -n "$VIP_CIDR" ] || read -rp "Floating address for the app (CIDR, e.g. 192.168.10.50/24): " VIP_CIDR
[ -n "$VIP_IFACE" ] || VIP_IFACE="$(ip -4 -o route get 1.1.1.1 2>/dev/null | sed -n 's/.*dev \([^ ]*\).*/\1/p' | head -1)"
[ -n "$VIP_IFACE" ] || read -rp "Network interface for the floating address (e.g. eth0): " VIP_IFACE
if [ -z "${HEXARCH_ADMIN_PASS:-}" ]; then read -rsp "HexArch admin password: " HEXARCH_ADMIN_PASS; echo; fi
if [ -z "${HEXARCH_REPL_PASS:-}" ]; then
  HEXARCH_REPL_PASS="$(tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24)"
  echo "Replication password (needed by install-server2.sh, shown once): $HEXARCH_REPL_PASS"
fi
need MY_IP; need PEER_IP; need VIP_CIDR; need VIP_IFACE; need HEXARCH_ADMIN_PASS; need HEXARCH_REPL_PASS
DB_PASS="${HEXARCH_DB_PASS:-$(tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24)}"
PEER_TOKEN="${HEXARCH_PEER_TOKEN:-$(tr -dc 'A-Za-z0-9' </dev/urandom | head -c 32)}"
echo "Peer token (needed by install-server2.sh, shown once): $PEER_TOKEN"
echo "Database password (needed by install-server2.sh, shown once): $DB_PASS"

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
VER="${HEXARCH_VERSION:-1.24.0}"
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
mkdir -p "$D"/{pg-init,pg-conf,disks}
chmod 700 "$D"

# pg_hba: app from the docker host, replication from the two servers
cat > "$D/pg-conf/pg_hba.conf" <<EOF
local   all           all                                  trust
host    all           all           127.0.0.1/32           scram-sha-256
host    all           hexarch       172.16.0.0/12          scram-sha-256
host    all           hexarch       ${MY_IP}/32            scram-sha-256
host    replication   hexarch_repl  ${PEER_IP}/32          scram-sha-256
host    replication   hexarch_repl  ${MY_IP}/32            scram-sha-256
EOF

# first-boot SQL: replication user + slot for server 2
cat > "$D/pg-init/00-replication.sql" <<EOF
CREATE USER hexarch_repl WITH REPLICATION LOGIN PASSWORD '${HEXARCH_REPL_PASS}';
SELECT pg_create_physical_replication_slot('hexarch_s2', true);
EOF
chmod 600 "$D/pg-init/00-replication.sql" "$D/pg-conf/pg_hba.conf"

# disk map stub: fill with the JBOD's stable by-path devices (see docs/CONTAINER-HA.md)
cat > "$D/ha-disks.map" <<'EOF'
# bay  device   (one line per JBOD disk; find devices with: ls -l /dev/disk/by-path/)
#bay01  /dev/disk/by-path/pci-0000:00:00.0-scsi-0:0:0:0
#bay02  /dev/disk/by-path/pci-0000:00:00.0-scsi-0:0:1:0
EOF

# escape a value before it goes into the JSON config below
hx_esc(){ printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/\t/\\t/g'; }
say "HexArch config"
cat > "$D/config.json" <<EOF
{
  "node_id": "server1",
  "role": "active",
  "data_dir": "/var/lib/hexarch",
  "listen": ":8443",
  "public_host": "$(hx_esc "${VIP_CIDR%/*}")",
  "disk_globs": ["/srv/hexarch/disks/*"],
  "allow_non_mountpoint": false,
  "peer_token": "$(hx_esc "${PEER_TOKEN}")",
  "node_settings": {
    "ha_peer_url": "https://$(hx_esc "${PEER_IP}"):8443",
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
# read back: the app checks its own config once the container is up (see Start), and a
# syntax check here catches an escaping mistake before anything is started
if command -v jq >/dev/null 2>&1; then
  jq -e . "$D/config.json" >/dev/null || { echo "[FAIL] $D/config.json is not valid JSON: a value contains a quote or backslash; fix it and run again" >&2; exit 1; }
fi

cat > "$D/docker-compose.yml" <<EOF
name: hexarch
services:
  db:
    image: postgres:16-alpine
    container_name: hexarch-db-1
    restart: unless-stopped
    environment:
      POSTGRES_USER: hexarch
      POSTGRES_PASSWORD: ${DB_PASS}
      POSTGRES_DB: hexarch
    volumes:
      - pgdata:/var/lib/postgresql/data
      - $D/pg-init:/docker-entrypoint-initdb.d:ro
      - $D/pg-conf/pg_hba.conf:/etc/hexarch-pg/pg_hba.conf:ro
    ports:
      - ${MY_IP}:5432:5432
      - 127.0.0.1:5432:5432
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U hexarch -d hexarch"]
      interval: 5s
      timeout: 4s
      retries: 30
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
        condition: service_healthy
    # root + privileged: the HA hooks mount the JBOD disks (ntfs-3g / mount) and
    # manage the floating address on this host's interface. See docs/CONTAINER-HA.md.
    user: "0:0"
    privileged: true
    network_mode: host
    environment:
      HEXARCH_CONFIG: /etc/hexarch/config.json
      HEXARCH_DATABASE_URL: postgres://hexarch:${DB_PASS}@127.0.0.1:5432/hexarch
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
mkdir -p /srv/hexarch/disks

say "Start"
docker compose -f "$D/docker-compose.yml" up -d
for i in $(seq 1 60); do docker exec hexarch-app-1 hexarch config-check --config /etc/hexarch/config.json >/dev/null 2>&1 && break; sleep 2; done
docker exec hexarch-app-1 hexarch config-check --config /etc/hexarch/config.json || { echo "[FAIL] the app cannot load /etc/hexarch/config.json (lines above); fix the config and run: docker compose -f $D/docker-compose.yml up -d" >&2; exit 1; }
for i in $(seq 1 60); do docker exec hexarch-db-1 pg_isready -U hexarch -d hexarch >/dev/null 2>&1 && break; sleep 2; done
docker exec -e HEXARCH_PASSWORD="$HEXARCH_ADMIN_PASS" hexarch-app-1 hexarch user add admin admin
for i in $(seq 1 30); do curl -sk https://127.0.0.1:8443/api/v1/health >/dev/null 2>&1 && break; sleep 2; done
curl -sk https://127.0.0.1:8443/api/v1/health >/dev/null 2>&1 || { echo "app did not come up: docker logs hexarch-app-1"; exit 1; }

say "Release key (generated on THIS server; docs/RELEASE-KEY.md)"
if ! docker exec hexarch-app-1 test -f /var/lib/hexarch/release.key 2>/dev/null; then
  if [ -z "${HEXSIGN_PASSPHRASE:-}" ]; then
    read -rsp "Choose a passphrase for the release key (12+ characters): " HEXSIGN_PASSPHRASE; echo
    read -rsp "Type it again: " HEXSIGN_PASSPHRASE2; echo
    [ "$HEXSIGN_PASSPHRASE" = "$HEXSIGN_PASSPHRASE2" ] || { echo "passphrases differ"; exit 1; }
    unset HEXSIGN_PASSPHRASE2
  fi
  docker exec -e HEXSIGN_PASSPHRASE="$HEXSIGN_PASSPHRASE" hexarch-app-1 hexarch release-keygen -out /var/lib/hexarch/release.key -pub /var/lib/hexarch/release.pub
  unset HEXSIGN_PASSPHRASE
fi

say "Server 1 ready"
echo "Dashboard:  https://${MY_IP}:8443   (after pairing, use the floating address: https://${VIP_CIDR%/*})"
echo "Admin user: admin"
echo
echo "Next: fill in $D/ha-disks.map (ls -l /dev/disk/by-path/), then on server 2 run:"
echo "  sudo bash install-server2.sh"
echo "  with MY_IP=${PEER_IP} PRIMARY_IP=${MY_IP} VIP_CIDR=${VIP_CIDR} VIP_IFACE=<server2 iface>"
echo "  and the replication password + peer token shown above."
echo
echo "Then open the dashboard on server 1 -> High availability -> Add second node."

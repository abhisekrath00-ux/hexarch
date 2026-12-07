#!/usr/bin/env bash
# Online or offline container install. Run from this folder.
#   ./install-container.sh            builds (or loads ./images/*.tar.gz when present) and starts HexArch + PostgreSQL
#   ./install-container.sh --stop     stop the stack (data kept)
set -euo pipefail
cd "$(dirname "$0")"
command -v docker >/dev/null || { echo "Docker is not installed. Install Docker Engine 24+ with the compose plugin first."; exit 1; }
docker compose version >/dev/null 2>&1 || { echo "Docker Compose v2 plugin missing."; exit 1; }
[ "${1:-}" = "--stop" ] && { docker compose down; exit 0; }
if [ ! -f .env ]; then
  cp .env.example .env
  pw="$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 28)"
  sed -i "s/^HEXARCH_DB_PASSWORD=.*/HEXARCH_DB_PASSWORD=$pw/; s/^HEXARCH_NODE_ID=.*/HEXARCH_NODE_ID=$(hostname -s)/; s/^HEXARCH_PUBLIC_HOST=.*/HEXARCH_PUBLIC_HOST=$(hostname -f 2>/dev/null || hostname)/; s/^HEXARCH_UID=.*/HEXARCH_UID=$(id -u hexarch 2>/dev/null || echo 10001)/; s/^HEXARCH_GID=.*/HEXARCH_GID=$(id -g hexarch 2>/dev/null || echo 10001)/" .env
  chmod 600 .env
  echo "wrote .env (database password generated)"
fi
mkdir -p "$(grep ^HEXARCH_DISKS= .env | cut -d= -f2 || echo /srv/hexarch/disks)" 2>/dev/null || true
if ls images/*.tar.gz >/dev/null 2>&1; then
  for f in images/*.tar.gz; do echo "loading $f"; gunzip -c "$f" | docker load; done
  export HEXARCH_IMAGE="$(cat images/IMAGE_NAME)"
  docker compose up -d --no-build
else
  docker compose up -d --build
fi
echo "waiting for health..."
for i in $(seq 1 60); do
  s="$(docker inspect -f '{{.State.Health.Status}}' "$(docker compose ps -q hexarch)" 2>/dev/null || true)"
  [ "$s" = healthy ] && { echo "HexArch is healthy: https://$(grep ^HEXARCH_PUBLIC_HOST= .env | cut -d= -f2):$(grep ^HEXARCH_HTTPS_PORT= .env | cut -d= -f2 || echo 8443)"; exit 0; }
  sleep 2
done
echo "not healthy yet: docker compose logs hexarch"; exit 1

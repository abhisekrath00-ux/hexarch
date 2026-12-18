#!/usr/bin/env bash
# Run on a machine WITH internet + Docker. Produces hexarch-offline-<ver>.tar for an air-gapped site:
#   ./make-offline-bundle.sh [version] [--with-docker]
#   --with-docker  also download static Docker Engine + Compose plugin, so the site server needs nothing installed
# On the air-gapped server:  tar xf hexarch-offline-<ver>.tar && cd hexarch-offline && sudo ./hexarch-setup.sh
set -euo pipefail
VER="${1:-1.24.0}"; WITH_DOCKER=0; [ "${2:-}" = "--with-docker" ] || [ "${1:-}" = "--with-docker" ] && WITH_DOCKER=1
[ "${1:-}" = "--with-docker" ] && VER="1.24.0"
cd "$(dirname "$0")"
OUT="hexarch-offline"
rm -rf "$OUT"; mkdir -p "$OUT/images"
docker build -f Dockerfile -t "hexarch:$VER" ..
for img in postgres:16-alpine opensearchproject/opensearch:2.17.1 prom/prometheus:v2.54.1 grafana/grafana-oss:11.2.0 grafana/loki:3.5.1 timberio/vector:0.49.0-alpine; do docker pull "$img"; done
docker save "hexarch:$VER" | gzip >"$OUT/images/hexarch.tar.gz"
docker save postgres:16-alpine opensearchproject/opensearch:2.17.1 | gzip >"$OUT/images/postgres.tar.gz"
docker save prom/prometheus:v2.54.1 grafana/grafana-oss:11.2.0 | gzip >"$OUT/images/monitoring.tar.gz"
docker save grafana/loki:3.5.1 timberio/vector:0.49.0-alpine | gzip >"$OUT/images/logs.tar.gz"
echo "hexarch:$VER" >"$OUT/images/IMAGE_NAME"
cp -r docker-compose.yml docker-compose.hardware.yml docker-compose.monitoring.yml docker-compose.logs.yml monitoring .env.example hexarch-setup.sh install-container.sh "$OUT/"
cp ../dist/hexarch-*-linux-amd64/hexarch "$OUT/hexarch" 2>/dev/null || (cd .. && go build -o "container/$OUT/hexarch" ./cmd/hexarch)
sed -i 's#^    build:#    #; /^      context: \.\.$/d; /^      dockerfile: container\/Dockerfile$/d' "$OUT/docker-compose.yml"
if [ "$WITH_DOCKER" = 1 ]; then
  mkdir -p "$OUT/docker-offline"
  curl -fL https://download.docker.com/linux/static/stable/x86_64/docker-27.3.1.tgz -o "$OUT/docker-offline/docker-27.3.1.tgz"
  curl -fL https://github.com/docker/compose/releases/download/v2.29.7/docker-compose-linux-x86_64 -o "$OUT/docker-offline/docker-compose"
fi
cp ../docs/CONTAINERS.md "$OUT/README.md" 2>/dev/null || true
(cd "$OUT" && sha256sum images/* >SHA256SUMS)
tar cf "hexarch-offline-$VER.tar" "$OUT"
echo "created $(pwd)/hexarch-offline-$VER.tar"

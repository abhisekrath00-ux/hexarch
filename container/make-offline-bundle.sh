#!/usr/bin/env bash
# Run on a machine WITH internet + Docker. Produces hexarch-offline-<ver>.tar for an air-gapped site:
#   ./make-offline-bundle.sh [version]
# On the air-gapped server:  tar xf hexarch-offline-<ver>.tar && cd hexarch-offline && ./install-container.sh
set -euo pipefail
VER="${1:-1.1.0}"
cd "$(dirname "$0")"
OUT="hexarch-offline"
rm -rf "$OUT"; mkdir -p "$OUT/images"
docker build -f Dockerfile -t "hexarch:$VER" ..
docker pull postgres:16-alpine
docker save "hexarch:$VER" | gzip >"$OUT/images/hexarch.tar.gz"
docker save postgres:16-alpine | gzip >"$OUT/images/postgres.tar.gz"
echo "hexarch:$VER" >"$OUT/images/IMAGE_NAME"
cp docker-compose.yml docker-compose.hardware.yml .env.example install-container.sh "$OUT/"
sed -i 's#^    build:#    #; /^      context: \.\.$/d; /^      dockerfile: container\/Dockerfile$/d' "$OUT/docker-compose.yml"
cp ../docs/CONTAINERS.md "$OUT/README.md" 2>/dev/null || true
(cd "$OUT" && sha256sum images/* >SHA256SUMS)
tar cf "hexarch-offline-$VER.tar" "$OUT"
echo "created $(pwd)/hexarch-offline-$VER.tar"

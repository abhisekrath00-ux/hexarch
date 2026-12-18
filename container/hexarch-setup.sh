#!/usr/bin/env bash
# HexArch single-command container setup. Checks what is missing and sets it up.
#
#   sudo ./hexarch-setup.sh                     interactive: checks, asks for the static IP, installs, starts
#   sudo ./hexarch-setup.sh --check             only report what is missing (changes nothing)
#   sudo ./hexarch-setup.sh --yes --interface eth0 --ip 10.0.0.20/24 --gateway 10.0.0.1 [--dns 10.0.0.2]
#   options: --monitoring (Prometheus + Grafana)  --logs (Loki + Vector, implies --monitoring)
#            --ntp-server (serve time to the LAN)  --disks DIR
#            --keep-ip (do not touch the host network; use the address the server already has)
#            --stop (stop the stack, data is kept)
# Works offline: put the Docker packages in ./docker-offline/ and the images in ./images/ (see make-offline-bundle.sh).
set -uo pipefail
[ -f "$0" ] && cd "$(dirname "$0")"
CHECK=0 YES=0 MON=0 NTPS=0 KEEPIP=0 IFACE="" IPCIDR="" GW="" DNS="" DISKS=""
while [ $# -gt 0 ]; do
  case "$1" in
    --check) CHECK=1;; --yes|-y) YES=1;; --monitoring) MON=1;; --logs) LOGS=1; MON=1;; --ntp-server) NTPS=1;; --keep-ip) KEEPIP=1;;
    --interface) IFACE="$2"; shift;; --ip) IPCIDR="$2"; shift;; --gateway) GW="$2"; shift;; --dns) DNS="$2"; shift;;
    --disks) DISKS="$2"; shift;;
    --stop) docker compose down; exit $?;;
    -h|--help) sed -n 2,11p "$0"; exit 0;;
    *) echo "unknown option $1"; exit 2;;
  esac; shift
done
SUDO=""; [ "$(id -u)" -ne 0 ] && SUDO="sudo"
BLOCK=0; WARN=0
ok()   { printf '  [ ok ] %s\n' "$*"; }
warn() { printf '  [warn] %s\n' "$*"; WARN=$((WARN+1)); }
bad()  { printf '  [MISS] %s\n' "$*"; BLOCK=$((BLOCK+1)); }
fix()  { printf '  [ fix] %s\n' "$*"; }
say()  { printf '\n== %s\n' "$*"; }
online() { timeout 4 bash -c 'exec 3<>/dev/tcp/1.1.1.1/53' 2>/dev/null; }
pm=""; for c in apt-get dnf yum zypper; do command -v $c >/dev/null 2>&1 && { pm=$c; break; }; done
ask() { # ask "question" default
  [ "$YES" = 1 ] && { echo "$2"; return; }
  [ -t 0 ] || { echo "$2"; return; }
  read -r -p "$1 [$2]: " a; echo "${a:-$2}"
}

VER="${HEXARCH_VERSION:-1.24.0}"
REPO="${HEXARCH_REPO:-https://github.com/abhisekrath00-ux/hexarch}"
if [ ! -f docker-compose.yml ]; then
  say "Fetching the HexArch $VER files"
  tmp="$(mktemp -d)"
  url="$REPO/releases/download/v$VER/hexarch-$VER-linux-amd64.tar.gz"
  if command -v curl >/dev/null 2>&1; then curl -fL --retry 3 "$url" -o "$tmp/hx.tgz" || { echo "cannot download $url"; exit 1; }
  elif command -v wget >/dev/null 2>&1; then wget -qO "$tmp/hx.tgz" "$url" || { echo "cannot download $url"; exit 1; }
  else echo "need curl or wget to fetch $url"; exit 1; fi
  tar -xzf "$tmp/hx.tgz" -C "$tmp" || { echo "cannot unpack the download"; exit 1; }
  cd "$tmp/hexarch-$VER-linux-amd64/container" || { echo "unexpected archive layout"; exit 1; }
  ok "files ready in $PWD"
fi

say "Checking this server"
[ "$(uname -s)" = Linux ] && ok "Linux $(uname -r), $(uname -m)" || bad "Linux is required (this is $(uname -s))"
[ "$(id -u)" -eq 0 ] || command -v sudo >/dev/null 2>&1 && ok "administrator rights available" || bad "run as root or install sudo"
mem=$(awk '/MemTotal/{print int($2/1024)}' /proc/meminfo 2>/dev/null || echo 0)
[ "${mem:-0}" -ge 3500 ] && ok "memory ${mem} MB" || warn "memory ${mem} MB; 4 GB or more is recommended (PostgreSQL + HexArch)"
free_gb=$(df -Pk /var/lib 2>/dev/null | awk 'NR==2{print int($4/1048576)}')
[ "${free_gb:-0}" -ge 10 ] && ok "free space for containers and database ${free_gb} GB" || warn "only ${free_gb:-0} GB free under /var/lib; 10 GB or more is recommended"
if online; then ok "internet reachable (used only to install missing packages)"; else ok "no internet: installing from ./docker-offline and ./images only"; fi

say "Docker"
HAVE_DOCKER=0
if command -v docker >/dev/null 2>&1; then
  ok "docker $(docker --version 2>/dev/null | sed 's/Docker version //; s/,.*//')"; HAVE_DOCKER=1
else
  bad "Docker Engine is not installed"
fi
HAVE_COMPOSE=0
if [ $HAVE_DOCKER = 1 ] && docker compose version >/dev/null 2>&1; then ok "docker compose $(docker compose version --short 2>/dev/null)"; HAVE_COMPOSE=1
elif [ $HAVE_DOCKER = 1 ]; then bad "Docker Compose v2 plugin is not installed"; fi
DAEMON=0
if [ $HAVE_DOCKER = 1 ]; then
  if docker info >/dev/null 2>&1 || $SUDO docker info >/dev/null 2>&1; then ok "docker daemon is running"; DAEMON=1; else bad "docker daemon is not running"; fi
fi

say "Search engine host settings"
MAPC=$(cat /proc/sys/vm/max_map_count 2>/dev/null || echo 0)
NEED_MAPC=0
if [ "$MAPC" -ge 262144 ] 2>/dev/null; then ok "vm.max_map_count=$MAPC (OpenSearch needs 262144)"; else NEED_MAPC=1; warn "vm.max_map_count=$MAPC is too low for OpenSearch: will be raised to 262144"; fi
MEMKB=$(awk '/MemTotal/{print $2}' /proc/meminfo 2>/dev/null || echo 0)
if [ "$MEMKB" -ge 3500000 ] 2>/dev/null; then ok "memory $((MEMKB/1024)) MB"; else warn "memory $((MEMKB/1024)) MB: OpenSearch needs about 2 GB. Set HEXARCH_SEARCH_HEAP=512m in .env or stop the opensearch service; search then uses the built-in engine"; fi

say "Images"
IMGS=0
if ls images/*.tar.gz >/dev/null 2>&1; then ok "offline images found: $(ls images/*.tar.gz | wc -l) file(s)"; IMGS=1
elif online; then ok "internet available: the HexArch image will be built from the public source and the other images pulled"; IMGS=1
else bad "no images/*.tar.gz and no internet: copy the offline bundle (make-offline-bundle.sh) to this server"; fi

say "Archive disks"
DISKS="${DISKS:-$(grep -s '^HEXARCH_DISKS=' .env | cut -d= -f2)}"; DISKS="${DISKS:-/srv/hexarch/disks}"
if [ -d "$DISKS" ]; then ok "disk folder $DISKS exists"; else warn "disk folder $DISKS does not exist yet (will be created)"; fi
n=0; nontfs=0
if [ -d "$DISKS" ]; then
  for m in "$DISKS"/*/; do
    [ -d "$m" ] || continue
    if mountpoint -q "$m" 2>/dev/null; then
      n=$((n+1)); t=$(findmnt -n -o FSTYPE "$m" 2>/dev/null)
      case "$t" in ntfs|ntfs3|ntfs-3g|fuseblk|fuse.ntfs-3g) ;; *) nontfs=$((nontfs+1)); warn "$m is $t, not NTFS (Windows PCs cannot read it directly)";; esac
    fi
  done
fi
if [ "$n" -gt 0 ] && [ "$nontfs" = 0 ]; then ok "$n mounted disk(s), all NTFS"
elif [ "$n" = 0 ]; then warn "no disks are mounted under $DISKS yet. Format each as NTFS and mount it (docs/WINDOWS-NTFS.md), then add it in the web page"; fi

say "Ports"
for p in "8443/tcp HTTPS web and API" "2222/tcp SFTP ingest" "2121/tcp FTPS ingest"; do
  set -- $p; port=${1%/*}
  if ss -ltn 2>/dev/null | awk '{print $4}' | grep -q ":${port}\$"; then warn "port $port is already in use ($2 $3 $4)"; else ok "port $1 free"; fi
done
if [ "$NTPS" = 1 ]; then ss -lun 2>/dev/null | awk '{print $4}' | grep -q ':123$' && warn "UDP 123 is used by another time service (chrony/ntpd). Stop it or do not use --ntp-server" || ok "UDP 123 free for the built-in NTP server"; fi

say "Network address"
cur_ip=$(ip -4 -o addr show scope global 2>/dev/null | awk '{print $2" "$4}' | head -3)
dyn=$(ip -4 -o addr show scope global 2>/dev/null | grep -c ' dynamic ' || true)
[ -n "$cur_ip" ] && echo "$cur_ip" | sed 's/^/         /'
[ "${dyn:-0}" -gt 0 ] && warn "an address comes from DHCP. HexArch is meant for a fixed address: it will be replaced by a static one below"
command -v timedatectl >/dev/null 2>&1 && { timedatectl show -p NTPSynchronized --value 2>/dev/null | grep -q yes && ok "system clock is NTP synchronised" || warn "system clock is not NTP synchronised (fine when offline: use the host clock or --ntp-server)"; }

say "Result"
if [ "$BLOCK" -gt 0 ]; then echo "  $BLOCK item(s) missing, $WARN warning(s)."; else echo "  nothing missing, $WARN warning(s)."; fi
[ "$CHECK" = 1 ] && { [ "$BLOCK" -gt 0 ] && exit 1 || exit 0; }

# ---------------- set up what is missing ----------------
install_docker() {
  say "Installing Docker"
  if ls docker-offline/*.deb >/dev/null 2>&1; then fix "from docker-offline/*.deb"; $SUDO dpkg -i docker-offline/*.deb || return 1
  elif ls docker-offline/*.rpm >/dev/null 2>&1; then fix "from docker-offline/*.rpm"; $SUDO rpm -Uvh --replacepkgs docker-offline/*.rpm || return 1
  elif ls docker-offline/docker-*.tgz >/dev/null 2>&1; then
    fix "static Docker binaries from docker-offline/"; $SUDO tar xzf docker-offline/docker-*.tgz -C /usr/local/bin --strip-components=1 || return 1
    if [ -f docker-offline/docker-compose ]; then $SUDO mkdir -p /usr/local/lib/docker/cli-plugins && $SUDO install -m 755 docker-offline/docker-compose /usr/local/lib/docker/cli-plugins/docker-compose; fi
    if [ ! -f /etc/systemd/system/docker.service ]; then
      $SUDO tee /etc/systemd/system/docker.service >/dev/null <<UNIT
[Unit]
Description=Docker Engine
After=network.target
[Service]
ExecStart=/usr/local/bin/dockerd
Restart=always
[Install]
WantedBy=multi-user.target
UNIT
      $SUDO groupadd -f docker; $SUDO systemctl daemon-reload
    fi
  elif online && [ -n "$pm" ]; then
    fix "from the distribution repository ($pm)"
    case "$pm" in
      apt-get) $SUDO apt-get update -y && $SUDO apt-get install -y docker.io docker-compose-v2 || $SUDO apt-get install -y docker.io docker-compose-plugin;;
      dnf|yum) $SUDO $pm install -y docker docker-compose-plugin || $SUDO $pm install -y moby-engine docker-compose;;
      zypper) $SUDO zypper --non-interactive install docker docker-compose;;
    esac || return 1
  else
    echo "  No internet and no ./docker-offline folder. On a connected machine run: ./make-offline-bundle.sh --with-docker, copy the result here."; return 1
  fi
  $SUDO systemctl enable --now docker 2>/dev/null || true
  return 0
}
if [ $HAVE_DOCKER = 0 ] || [ $HAVE_COMPOSE = 0 ]; then install_docker || { echo "Docker could not be installed."; exit 1; }; fi
if ! ($SUDO docker info >/dev/null 2>&1); then $SUDO systemctl enable --now docker 2>/dev/null; sleep 3; fi
$SUDO docker info >/dev/null 2>&1 || { echo "Docker daemon still not running. Try: sudo systemctl status docker"; exit 1; }
$SUDO docker compose version >/dev/null 2>&1 || { echo "Docker Compose v2 plugin still missing."; exit 1; }
[ "$IMGS" = 1 ] || exit 1

# ---------------- static IP ----------------
if [ "$KEEPIP" = 0 ]; then
  say "Static IP address (no DHCP)"
  def_if=$(ip -4 route show default 2>/dev/null | awk '{print $5; exit}'); [ -n "$def_if" ] || def_if=$(ip -o link show up 2>/dev/null | awk -F': ' '$2!="lo"{print $2; exit}')
  def_ip=$(ip -4 -o addr show dev "${def_if:-lo}" scope global 2>/dev/null | awk '{print $4; exit}')
  def_gw=$(ip -4 route show default 2>/dev/null | awk '{print $3; exit}')
  [ -n "$IFACE" ] || IFACE=$(ask "Network interface" "${def_if:-eth0}")
  [ -n "$IPCIDR" ] || IPCIDR=$(ask "Static IP address with prefix" "${def_ip:-192.168.10.20/24}")
  [ -n "$GW" ] || GW=$(ask "Gateway (empty = none)" "${def_gw:-}")
  case "$IPCIDR" in */*) ;; *) echo "Address must look like 192.168.10.20/24"; exit 2;; esac
  args=(netcfg --interface "$IFACE" --address "$IPCIDR"); [ -n "$GW" ] && args+=(--gateway "$GW"); [ -n "$DNS" ] && args+=(--dns "$DNS")
  HEXBIN=""; for b in ../hexarch ./hexarch ../bin/hexarch /usr/local/bin/hexarch; do [ -x "$b" ] && HEXBIN="$b" && break; done
  if [ -z "$HEXBIN" ]; then warn "the hexarch binary was not found next to this folder: cannot set the IP. Use the Network page or --keep-ip"
  else
    "$HEXBIN" "${args[@]}" || { echo "Address rejected."; exit 2; }
    if [ "$YES" = 1 ]; then $SUDO "$HEXBIN" "${args[@]}" --apply --yes || exit 1
    else $SUDO "$HEXBIN" "${args[@]}" --apply || exit 1; fi
  fi
  BIND_IP="${IPCIDR%/*}"
else
  BIND_IP=""
  first_ip=$(ip -4 -o addr show scope global 2>/dev/null | awk '{print $4; exit}'); first_ip="${first_ip%/*}"
  [ -n "$first_ip" ] && setenv_pending_host="$first_ip"
fi

# ---------------- configuration ----------------
say "Configuration"
if [ ! -f .env ]; then
  cp .env.example .env
  rnd() { head -c 48 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c "$1"; }
  sed -i "s/^HEXARCH_DB_PASSWORD=.*/HEXARCH_DB_PASSWORD=$(rnd 28)/; s/^HEXARCH_NODE_ID=.*/HEXARCH_NODE_ID=$(hostname -s)/; s/^HEXARCH_METRICS_TOKEN=.*/HEXARCH_METRICS_TOKEN=$(rnd 40)/; s/^GRAFANA_ADMIN_PASSWORD=.*/GRAFANA_ADMIN_PASSWORD=$(rnd 20)/; s/^HEXARCH_UID=.*/HEXARCH_UID=$(id -u hexarch 2>/dev/null || echo 10001)/; s/^HEXARCH_GID=.*/HEXARCH_GID=$(id -g hexarch 2>/dev/null || echo 10001)/" .env
  chmod 600 .env; fix "wrote .env (database password and metrics token generated)"
fi
setenv() { grep -q "^$1=" .env && sed -i "s|^$1=.*|$1=$2|" .env || echo "$1=$2" >> .env; }
[ -n "${BIND_IP:-}" ] && { setenv HEXARCH_BIND_IP "$BIND_IP"; setenv HEXARCH_PUBLIC_HOST "$BIND_IP"; }
[ -z "${BIND_IP:-}" ] && [ -n "${setenv_pending_host:-}" ] && grep -q '^HEXARCH_PUBLIC_HOST=archive.example.local' .env && setenv HEXARCH_PUBLIC_HOST "$setenv_pending_host"
setenv HEXARCH_DISKS "$DISKS"
$SUDO mkdir -p "$DISKS"
FILES=(-f docker-compose.yml); [ "$MON" = 1 ] && FILES+=(-f docker-compose.monitoring.yml); [ "${LOGS:-0}" = 1 ] && FILES+=(-f docker-compose.logs.yml)
$SUDO test -n "$(grep '^HEXARCH_IMAGE=' .env)" || true

# ---------------- images and start ----------------
if [ "${NEED_MAPC:-0}" = 1 ]; then
  fix "raising vm.max_map_count to 262144 (and keeping it after reboot)"
  $SUDO sysctl -w vm.max_map_count=262144 >/dev/null 2>&1 || warn "could not set vm.max_map_count; OpenSearch may not start (search falls back to the built-in engine)"
  echo 'vm.max_map_count=262144' | $SUDO tee /etc/sysctl.d/99-hexarch-opensearch.conf >/dev/null 2>&1 || true
fi
say "Starting HexArch"
if ls images/*.tar.gz >/dev/null 2>&1; then
  for f in images/*.tar.gz; do fix "loading $f"; gunzip -c "$f" | $SUDO docker load >/dev/null; done
  export HEXARCH_IMAGE="$(cat images/IMAGE_NAME)"
  $SUDO --preserve-env=HEXARCH_IMAGE docker compose "${FILES[@]}" up -d --no-build || exit 1
elif [ -n "${HEXARCH_IMAGE_URL:-}" ]; then
  fix "downloading the HexArch image from HEXARCH_IMAGE_URL"
  img="$(mktemp)"
  if command -v curl >/dev/null 2>&1; then curl -fL --retry 3 "$HEXARCH_IMAGE_URL" -o "$img" || exit 1; else wget -qO "$img" "$HEXARCH_IMAGE_URL" || exit 1; fi
  case "$HEXARCH_IMAGE_URL" in *.gz) gunzip -c "$img" | $SUDO docker load;; *) $SUDO docker load -i "$img";; esac
  export HEXARCH_IMAGE="$($SUDO docker images --format '{{.Repository}}:{{.Tag}}' | grep '^hexarch:' | sort -V | tail -1)"
  [ -n "$HEXARCH_IMAGE" ] || { echo "the downloaded file did not contain a hexarch image"; exit 1; }
  $SUDO --preserve-env=HEXARCH_IMAGE docker compose "${FILES[@]}" up -d --no-build || exit 1
else
  fix "building the HexArch image from the public source at v$VER (a few minutes, once)"
  command -v git >/dev/null 2>&1 || { case "$pm" in apt-get) $SUDO apt-get update -y && $SUDO apt-get install -y git;; *) $SUDO $pm install -y git;; esac; }
  src="$(mktemp -d)/hexarch-src"
  git clone -q --depth 1 --branch "v$VER" "$REPO" "$src" 2>/dev/null || git clone -q --depth 1 "$REPO" "$src" || { echo "cannot fetch the source from $REPO"; exit 1; }
  $SUDO docker build -q -f "$src/container/Dockerfile" -t "hexarch:$VER" "$src" || { echo "image build failed"; exit 1; }
  export HEXARCH_IMAGE="hexarch:$VER"
  $SUDO --preserve-env=HEXARCH_IMAGE docker compose "${FILES[@]}" up -d --no-build || exit 1
fi
[ "$NTPS" = 1 ] && fix "turn the built-in NTP server on in the web page: Network and time"
host=$(grep '^HEXARCH_PUBLIC_HOST=' .env | cut -d= -f2); port=$(grep '^HEXARCH_HTTPS_PORT=' .env | cut -d= -f2); port="${port:-8443}"
for i in $(seq 1 90); do
  cid=$($SUDO docker compose "${FILES[@]}" ps -q hexarch 2>/dev/null)
  s=$($SUDO docker inspect -f '{{.State.Health.Status}}' "$cid" 2>/dev/null || true)
  if [ "$s" = healthy ]; then
    # read the config back inside the running container before calling this a success
    $SUDO docker compose "${FILES[@]}" exec -T hexarch hexarch install-check --config /etc/hexarch/config.json \
      || { echo "HexArch is up but install-check reported [FAIL] lines above; nothing is reported as ready until they are fixed."; exit 1; }
    printf '\nHexArch is running: https://%s:%s\nOpen it, create the administrator, then use "Network and time" to check the address and the clock.\n' "$host" "$port"; exit 0
  fi
  sleep 2
done
echo "HexArch did not become healthy in 3 minutes. See: docker compose logs hexarch"; exit 1

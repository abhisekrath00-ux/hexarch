#!/usr/bin/env bash
# HexArch installer for Linux (Debian, Ubuntu, Proxmox VM guests, RHEL family).
# Usage:  sudo ./install.sh [--yes] [--disks GLOB] [--host NAME] [--no-start] [--no-systemd]
#                         [--db postgres|sqlite] [--database-url postgres://...]
# Catalog database: PostgreSQL is the default (installed locally unless you pass --database-url).
# SQLite is for small single-user installs only.
# Run from the unpacked release folder (it needs the 'hexarch' binary next to it).
# Testing: set HEXARCH_ROOT=/some/dir to install into a staging folder without root.
set -euo pipefail

ROOT="${HEXARCH_ROOT:-}"
DBMODE=postgres; DBURL=""; YES=0; DISKS="/srv/hexarch/disks/*"; HOST=""; START=1; SYSTEMD=1
while [ $# -gt 0 ]; do
  case "$1" in
    --yes|-y) YES=1;; --disks) DISKS="$2"; shift;; --host) HOST="$2"; shift;;
    --db) DBMODE="$2"; shift;; --database-url) DBURL="$2"; DBMODE=external; shift;; --no-start) START=0;; --no-systemd) SYSTEMD=0;; -h|--help) sed -n 2,9p "$0"; exit 0;;
    *) echo "unknown option $1"; exit 2;;
  esac; shift
done

C0=$'\e[0m'; CB=$'\e[1m'; CD=$'\e[2m'; CC=$'\e[38;5;75m'; CG=$'\e[38;5;78m'; CE=$'\e[38;5;203m'; CY=$'\e[38;5;221m'
say(){ printf '  %s%s%s\n' "$CC" "$*" "$C0"; }
ok(){ printf '  %s✓%s %s\n' "$CG" "$C0" "$*"; }
die(){ printf '  %s✗ %s%s\n' "$CE" "$*" "$C0"; exit 1; }
step(){ local m="$1"; shift; local f=('⠋' '⠙' '⠹' '⠸' '⠼' '⠴' '⠦' '⠧' '⠇' '⠏'); "$@" >/tmp/hexarch-install.log 2>&1 & local p=$! i=0
  while kill -0 $p 2>/dev/null; do printf '\r  %s%s%s %s' "$CC" "${f[i++%10]}" "$C0" "$m"; sleep .08; done
  if wait $p; then printf '\r  %s✓%s %s\n' "$CG" "$C0" "$m"; else printf '\r  %s✗%s %s\n' "$CE" "$C0" "$m"; tail -5 /tmp/hexarch-install.log; exit 1; fi; }

clear 2>/dev/null || true
printf '%s' "$CB"
cat <<'ART'
 _   _               _             _     
| | | | _____  __   / \   _ __ ___| |__  
| |_| |/ _ \ \/ /  / _ \ | '__/ __| '_ \ 
|  _  |  __/>  <  / ___ \| | | (__| | | |
|_| |_|\___/_/\_\/_/   \_\_|  \___|_| |_|
ART
printf '%s  archival storage installer\n  Made with ❤️  by Hexmon Technology%s\n\n' "$C0$CD" "$C0"

[ -z "$ROOT" ] && [ "$(id -u)" -ne 0 ] && die "run as root: sudo ./install.sh"
[ "$(uname -s)" = Linux ] || die "this installer is for Linux; use install.ps1 on Windows"
HERE="$(cd "$(dirname "$0")" && pwd)"
BIN="$HERE/hexarch"; [ -x "$BIN" ] || BIN="$HERE/../hexarch"; [ -x "$BIN" ] || die "hexarch binary not found next to install.sh"
"$BIN" version >/dev/null 2>&1 || die "the hexarch binary does not run on this machine (wrong CPU type?)"

[ -z "$HOST" ] && HOST="$(hostname -f 2>/dev/null || hostname)"
if [ "$YES" -eq 0 ]; then
  read -r -p "  Server name or IP clients will use [$HOST]: " a; [ -n "$a" ] && HOST="$a"
  read -r -p "  Where are the archive disks mounted? (glob) [$DISKS]: " a; [ -n "$a" ] && DISKS="$a"
fi

case "$DBMODE" in postgres|sqlite|external) ;; *) die "--db must be postgres or sqlite";; esac
CONF="$ROOT/etc/hexarch"; DATA="$ROOT/var/lib/hexarch"; PREFIX="$ROOT/usr/local/bin"
step "creating folders" bash -c "mkdir -p '$CONF' '$DATA' '$PREFIX' '$ROOT/srv/hexarch/disks'"
if [ -z "$ROOT" ]; then id hexarch >/dev/null 2>&1 || step "creating service user" useradd --system --home "$DATA" --shell /usr/sbin/nologin hexarch; fi
step "installing program" install -m 0755 "$BIN" "$PREFIX/hexarch"
setup_postgres(){
  command -v psql >/dev/null 2>&1 && pg_isready >/dev/null 2>&1 && return 0
  if command -v apt-get >/dev/null; then DEBIAN_FRONTEND=noninteractive apt-get install -y postgresql
  elif command -v dnf >/dev/null; then dnf install -y postgresql-server && { [ -d /var/lib/pgsql/data/base ] || postgresql-setup --initdb; } && systemctl enable --now postgresql
  else echo "no apt-get or dnf: install PostgreSQL 14+ yourself and rerun with --database-url"; return 1; fi
  systemctl enable --now postgresql 2>/dev/null || true
  for _ in $(seq 1 30); do pg_isready >/dev/null 2>&1 && return 0; sleep 1; done; return 1
}
if [ "$DBMODE" = postgres ] && [ ! -f "$CONF/config.json" ]; then
  if [ -n "$ROOT" ]; then DBURL="postgres://hexarch:CHANGE-ME@127.0.0.1:5432/hexarch"; say "staging run: PostgreSQL not installed, URL placeholder written"
  else
    step "installing PostgreSQL" setup_postgres
    PGPW="$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 28)"
    step "creating the catalog database" bash -c "cd /tmp && (sudo -u postgres psql -tAc \"SELECT 1 FROM pg_roles WHERE rolname='hexarch'\" | grep -q 1 && sudo -u postgres psql -c \"ALTER ROLE hexarch PASSWORD '$PGPW'\" || sudo -u postgres psql -c \"CREATE ROLE hexarch LOGIN PASSWORD '$PGPW'\") && (sudo -u postgres psql -tAc \"SELECT 1 FROM pg_database WHERE datname='hexarch'\" | grep -q 1 || sudo -u postgres createdb -O hexarch hexarch)"
    DBURL="postgres://hexarch:$PGPW@127.0.0.1:5432/hexarch"
  fi
fi
# --- config write helpers -----------------------------------------------------------
# Every value that goes into a JSON config file is escaped, and every config file written
# here is read back with the program itself before this script reports success. A config
# that does not load used to be discovered by a service that never started.
hx_esc(){ printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/\t/\\t/g'; }
hx_check_config(){
  if _cc="$("$2" config-check --config "$1" 2>&1)"; then
    printf '  [ok] config read back and checked: %s\n' "$1"
    return 0
  fi
  printf '\n  The config just written does not load:\n' >&2
  printf '%s\n' "$_cc" | sed 's/^/    /' >&2
  printf '  Fix the [ERROR] line above and run the installer again; nothing was started.\n' >&2
  exit 1
}
hx_install_check(){
  if ! "$1" install-check --config "$2"; then
    printf '\n  install-check reported [FAIL] lines above: this install is NOT ready.\n' >&2
    exit 1
  fi
}

HXBIN="$PREFIX/hexarch"; [ -x "$HXBIN" ] || HXBIN="$BIN"
DBLINE=""; [ -n "$DBURL" ] && DBLINE=$'\n  "database_url": "'"$(hx_esc "$DBURL")"'",'
[ "$DBMODE" = sqlite ] && DBLINE=$'\n  "database": "sqlite",'
# disk_globs is always a JSON array with one element per comma-separated glob. A single glob
# written as a bare string is what stopped an install before ("cannot unmarshal string into
# Go struct field Config.disk_globs of type []string").
GLOBJSON=""
_oldifs=$IFS; IFS=','
for _g in $DISKS; do
  _g="$(printf '%s' "$_g" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')"
  if [ -n "$_g" ]; then
    if [ -n "$GLOBJSON" ]; then GLOBJSON="$GLOBJSON, "; fi
    GLOBJSON="$GLOBJSON\"$(hx_esc "$_g")\""
  fi
done
IFS=$_oldifs
if [ ! -f "$CONF/config.json" ]; then
  cat >"$CONF/config.json" <<JSON
{
  "node_id": "$(hx_esc "$(hostname -s)")",
  "role": "active",
  "data_dir": "/var/lib/hexarch",$DBLINE
  "listen": ":8443",
  "public_host": "$(hx_esc "$HOST")",
  "disk_globs": [${GLOBJSON}]
}
JSON
  ok "wrote $CONF/config.json"
else ok "kept your existing $CONF/config.json"; fi
hx_check_config "$CONF/config.json" "$HXBIN"
[ -z "$ROOT" ] && chown -R hexarch:hexarch "$DATA" && chown root:hexarch "$CONF/config.json" && chmod 640 "$CONF/config.json"

if [ -z "$ROOT" ]; then
  PM=""; command -v apt-get >/dev/null && PM="apt-get install -y smartmontools sg3-utils"; command -v dnf >/dev/null && PM="dnf install -y smartmontools sg3_utils"
  [ -n "$PM" ] && step "installing disk tools (smartctl, sg_ses)" bash -c "$PM" || say "install smartmontools and sg3_utils for SMART and bay LEDs"
fi

if [ "$SYSTEMD" -eq 1 ] && [ -z "$ROOT" ] && command -v systemctl >/dev/null; then
  cat >/etc/systemd/system/hexarch.service <<'UNIT'
[Unit]
Description=HexArch archival storage
After=network-online.target local-fs.target postgresql.service
Wants=network-online.target
Wants=postgresql.service

[Service]
User=hexarch
Group=hexarch
ExecStart=/usr/local/bin/hexarch serve --config /etc/hexarch/config.json
Restart=on-failure
RestartSec=5
AmbientCapabilities=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ProtectSystem=full
ProtectHome=true
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
UNIT
  step "registering the service" systemctl daemon-reload
  if [ "$START" -eq 1 ]; then
    step "starting HexArch" bash -c "systemctl enable --now hexarch && sleep 2 && systemctl is-active hexarch"
    hx_install_check "$HXBIN" "$CONF/config.json"
  fi
else say "systemd not used: start with  hexarch serve --config $CONF/config.json"; fi

# Release signing key, generated on THIS server (docs/RELEASE-KEY.md). The private
# key never leaves the machine; the owner only chooses the passphrase.
if [ ! -f "$DATA/release.key" ]; then
  if [ -n "${HEXSIGN_PASSPHRASE:-}" ]; then
    "$BIN" release-keygen -out "$DATA/release.key" -pub "$DATA/release.pub" >/dev/null && \
      printf '  [ok] release key generated at %s/release.key (back it up offline)\n' "$DATA"
  elif [ -t 0 ]; then
    printf '\n  Release signing key: generated on this server. Choose a passphrase (12+ characters).\n'
    "$BIN" release-keygen -out "$DATA/release.key" -pub "$DATA/release.pub" || \
      printf '  release key skipped (run it later: %s release-keygen -out %s/release.key -pub %s/release.pub)\n' "$BIN" "$DATA" "$DATA"
  else
    printf '  release key skipped (no terminal). Later: %s release-keygen -out %s/release.key -pub %s/release.pub\n' "$BIN" "$DATA" "$DATA"
  fi
fi

printf '\n  %sHexArch is installed.%s\n\n' "$CG$CB" "$C0"
printf '  Open   %shttps://%s:8443%s  and create the administrator (first run).\n' "$CC" "$HOST" "$C0"
printf '  Trust  copy %s/var/lib/hexarch/tls/ca.crt to your PCs to remove the browser warning.\n' "$ROOT"
printf '  Menu   run %shexarch menu --config /etc/hexarch/config.json%s any time.\n' "$CC" "$C0"
printf '  Check  run %ssudo hexarch install-check --config /etc/hexarch/config.json%s any time (no login needed).\n' "$CC" "$C0"
printf '  Disks  initialise them in the web UI (Enclosure page) or mount them under %s.\n\n' "$DISKS"
if [ "$YES" -eq 0 ] && [ -z "$ROOT" ] && [ -t 0 ]; then read -r -p "  Open the menu now? [Y/n] " a; [ "${a:-Y}" != n ] && exec "$PREFIX/hexarch" menu --config /etc/hexarch/config.json; fi

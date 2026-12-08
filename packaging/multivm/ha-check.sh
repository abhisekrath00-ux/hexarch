#!/usr/bin/env bash
# Cron-friendly HA health check. Fails (exit 1) unless exactly one node is active and the VIP answers.
# Usage: ha-check.sh https://192.168.10.11:8443 https://192.168.10.12:8443 [https://192.168.10.50:8443]
set -uo pipefail
A="${1:-}"; B="${2:-}"; VIP="${3:-}"
[ -n "$A" ] && [ -n "$B" ] || { echo "usage: ha-check.sh URL-A URL-B [URL-VIP]"; exit 2; }
mode(){ curl -sk --max-time 10 "$1/api/v1/ha" | grep -o '"mode":"[a-z-]*"' | head -1 | cut -d'"' -f4; }
ma=$(mode "$A"); mb=$(mode "$B")
echo "A($A)=$ma  B($B)=$mb"
if [ "$ma" = active ] && [ "$mb" != active ] || [ "$mb" = active ] && [ "$ma" != active ]; then :; else
  echo "FAIL: not exactly one active node" >&2; exit 1
fi
if [ -n "$VIP" ]; then
  curl -sk --max-time 10 "$VIP/api/v1/health" | grep -q '"ok"' && echo "VIP ok" || { echo "FAIL: VIP does not answer" >&2; exit 1; }
fi
echo OK

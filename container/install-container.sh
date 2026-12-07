#!/usr/bin/env bash
# Kept for compatibility. The single-command installer is hexarch-setup.sh (checks, installs what is missing, static IP, start).
exec "$(dirname "$0")/hexarch-setup.sh" --keep-ip "$@"

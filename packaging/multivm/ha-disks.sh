#!/usr/bin/env bash
# Mount or unmount the shared HexArch disks on an HA node. HexArch runs this through the
# ha_mount_command / ha_umount_command settings at takeover and release. Nobody else should mount
# these disks: the standby must never hold them.
# Devices come from /etc/hexarch/ha-disks.map (one "device mountpoint" pair per line, # comments
# allowed). Use stable /dev/disk/by-path or by-id names, never /dev/sdX.
set -euo pipefail
MAP="${HA_DISKS_MAP:-/etc/hexarch/ha-disks.map}"
cmd="${1:-}"
[ "$cmd" = "mount" ] || [ "$cmd" = "umount" ] || { echo "usage: ha-disks.sh mount|umount|--list" >&2; exit 2; }
[ -f "$MAP" ] || { echo "ha-disks: no map file $MAP (create it with one 'device mountpoint' pair per line)" >&2; exit 1; }
rc=0
while read -r dev mp rest; do
  [ -n "${dev:-}" ] && [ "${dev#\#}" = "$dev" ] || continue
  [ -n "${mp:-}" ] || continue
  case "$cmd" in
    --list) printf '%s -> %s\n' "$dev" "$mp";;
    mount)
      if findmnt -rn "$mp" >/dev/null 2>&1; then echo "ha-disks: $mp already mounted"; continue; fi
      mkdir -p "$mp"
      if mount -t ntfs3 -o noatime,big_writes "$dev" "$mp" 2>/dev/null \
      || mount -t ntfs-3g -o noatime,big_writes "$dev" "$mp"; then
        echo "ha-disks: mounted $dev on $mp"
      else
        echo "ha-disks: FAILED to mount $dev on $mp" >&2; rc=1
      fi;;
    umount)
      if ! findmnt -rn "$mp" >/dev/null 2>&1; then echo "ha-disks: $mp not mounted"; continue; fi
      sync
      if umount "$mp"; then echo "ha-disks: unmounted $mp"; else echo "ha-disks: FAILED to unmount $mp" >&2; rc=1; fi;;
  esac
done < "$MAP"
exit $rc

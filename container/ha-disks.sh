#!/bin/sh
# hexarch-ha-disks mount|umount — HA disk hook for the HexArch container.
# Reads /etc/hexarch/ha-disks.map: lines "bay  device", e.g.
#   bay01  /dev/disk/by-path/pci-0000:18:00.0-scsi-0:0:0:0
# mount:   mounts each device (NTFS from the Windows path, or ext4/xfs) under
#          /srv/hexarch/disks/<bay> with ntfs-3g or the kernel driver.
# umount:  unmounts every bay it mounted. Unknown devices are skipped with a note.
# The container needs SYS_ADMIN, /dev/fuse and access to the disk devices
# (docker-compose.ha.yml runs it privileged for this reason).
set -u
MAP=/etc/hexarch/ha-disks.map
ROOT=/srv/hexarch/disks
act="${1:-}"
[ -f "$MAP" ] || { echo "ha-disks: no map at $MAP (fill it in on the host: /opt/hexarch/ha-disks.map)"; [ "$act" = "mount" ] && exit 1; exit 0; }
rc=0
while read -r bay dev rest; do
  case "$bay" in ''|\#*) continue;; esac
  mnt="$ROOT/$bay"
  if [ "$act" = "mount" ]; then
    mkdir -p "$mnt"
    if grep -qs " $mnt " /proc/mounts; then echo "ha-disks: $mnt already mounted"; continue; fi
    if [ ! -b "$dev" ]; then echo "ha-disks: $dev for $bay not present (cable? map?)"; rc=1; continue; fi
    if mount -t ntfs3 -o noatime "$dev" "$mnt" 2>/dev/null \
    || ntfs-3g -o noatime,big_writes "$dev" "$mnt" 2>/dev/null \
    || mount -o noatime "$dev" "$mnt"; then
      echo "ha-disks: mounted $dev at $mnt"
    else
      echo "ha-disks: FAILED to mount $dev"; rc=1
    fi
  elif [ "$act" = "umount" ]; then
    if grep -qs " $mnt " /proc/mounts; then
      umount "$mnt" && echo "ha-disks: unmounted $mnt" || { echo "ha-disks: FAILED to unmount $mnt"; rc=1; }
    fi
  else
    echo "usage: hexarch-ha-disks mount|umount" >&2; exit 2
  fi
done < "$MAP"
exit $rc

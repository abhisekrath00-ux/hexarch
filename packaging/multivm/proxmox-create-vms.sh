#!/usr/bin/env bash
# Print (or run) the qm commands that create the two HexArch VMs on a Proxmox host.
# Defaults: hx-a VMID 101, hx-b VMID 102, 4 cores, 8 GB, 40 GB on local-lvm, vmbr0, guest agent on.
# On a two-host setup, run it once per host with --only a / --only b.
#   ./proxmox-create-vms.sh --dry-run     # print only (default is dry-run)
#   sudo ./proxmox-create-vms.sh --run    # actually create
set -euo pipefail
RUN=0; ONLY=""; ID_A=101; ID_B=102; CORES=4; MEM=8192; DISK=40G; STORE=local-lvm; BRIDGE=vmbr0
while [ $# -gt 0 ]; do case "$1" in
  --run) RUN=1;; --dry-run) RUN=0;; --only) ONLY="$2"; shift;;
  --id-a) ID_A="$2"; shift;; --id-b) ID_B="$2"; shift;; --cores) CORES="$2"; shift;;
  --mem) MEM="$2"; shift;; --disk) DISK="$2"; shift;; --storage) STORE="$2"; shift;; --bridge) BRIDGE="$2"; shift;;
  -h|--help) sed -n 2,8p "$0"; exit 0;; *) echo "unknown option $1" >&2; exit 2;; esac; shift; done
mk(){ # id name
  cat <<CMDS
qm create $1 --name $2 --cores $CORES --memory $MEM --cpu host --ostype l26 \\
  --net0 virtio,bridge=$BRIDGE --scsi0 $STORE:$DISK --scsihw virtio-scsi-single \\
  --agent enabled=1 --boot order=scsi0
# after installing Debian/Ubuntu from ISO, pass through the SAS HBA (address from: lspci -nn | grep -i sas):
# qm set $1 --hostpci0 03:00.0,pcie=1
CMDS
}
echo "# HexArch HA VMs - review, then run with --run"
[ "$ONLY" != b ] && mk "$ID_A" hx-a
[ "$ONLY" != a ] && mk "$ID_B" hx-b
if [ "$RUN" = 1 ]; then
  command -v qm >/dev/null || { echo "qm not found: run this on the Proxmox host" >&2; exit 1; }
  for id in $ID_A $ID_B; do
    [ "$id" = "$ID_B" ] && [ "$ONLY" = a ] && continue
    [ "$id" = "$ID_A" ] && [ "$ONLY" = b ] && continue
    n=hx-a; [ "$id" = "$ID_B" ] && n=hx-b
    qm create "$id" --name "$n" --cores "$CORES" --memory "$MEM" --cpu host --ostype l26 \
      --net0 "virtio,bridge=$BRIDGE" --scsi0 "$STORE:$DISK" --scsihw virtio-scsi-single \
      --agent enabled=1 --boot order=scsi0 && echo "created $id ($n)"
  done
else echo "# dry run: nothing executed"; fi

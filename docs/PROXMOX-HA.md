# HexArch HA on Proxmox: two VMs, one archive

If you deploy on two bare-metal Windows Servers instead, use docs/windows/HA-WINDOWS.md; this guide is the virtualized alternative.

Audience: the administrator building the production install. Everything here uses only free,
open-source parts (Proxmox VE, Debian/Ubuntu guests, PostgreSQL, NTFS-3G/kernel ntfs3). No license
keys, no paid add-ons.

Test status: the HexArch side of every failover step in this guide (release, mount hook, takeover,
manifest catch-up, epoch fencing, standby write refusal) ran green in the automated two-node test
(`tests/ha/two-node-local.sh`, 19 of 20 checks pass, VIP check skipped). The Proxmox-specific steps
(VM creation, PCI passthrough, the fence command, a real VIP on a real NIC) were written for this
document and have NOT been run on a Proxmox host. Where a step is untested it says so.

## 1. What the HA pair looks like

```
                 service address (VIP)  192.168.10.50   <-- clients only ever use this
                          |
        +-----------------+-------------------+
        | VM hx-a (active)        VM hx-b (standby)
        | hexarch + PostgreSQL    hexarch + PostgreSQL     <- own catalog each, no replication
        | disks MOUNTED rw        disks NOT mounted
        +-----------------+-------------------+
                          |
              Seagate Exos X 5U84 (or any JBOD), NTFS disks
```

- **One active node at a time.** Only the active node mounts the disks and writes. The standby runs
  with the disks visible but NOT mounted, so it can never write to the NTFS volumes. Two writers on
  one NTFS volume corrupt it; the whole design exists to prevent that.
- **Each VM has its own catalog** (its own local PostgreSQL). There is no catalog streaming between
  the nodes. The standby's catalog is allowed to be stale: on takeover it restores the newest
  catalog snapshot that the active node keeps writing onto the disks themselves
  (`_ARCHIVE/catalog-backup/`, every `catalog_backup_hours`, default 6, plus one at every planned
  release), and then **replays the write manifests** on the disks to catch up everything since the
  snapshot. File data is never in the catalog; nothing is lost.
- **The VIP** (one extra static IP) is held by whichever node is active. HexArch can manage it
  itself (`ha_vip_cidr`, `ha_vip_iface`, built in since v1.11.0), or you can use keepalived
  (`GET /api/v1/ha/keepalived`). Clients, the PXE/boot integrations and your bookmarks point at the
  VIP only. See docs/HA-VIP.md.
- **Fencing** is how the standby makes sure the old node is really off before it mounts the disks.
  On Proxmox the natural fence is to stop the peer's VM (`qm stop`), over SSH or the Proxmox API.
  Automatic failover refuses to run without a working fence command.

## 2. Where the disks physically plug in

The Exos X 5U84 is a dual-ported SAS enclosure. Two ways to give both VMs access:

1. **Two Proxmox hosts (recommended).** One SAS HBA in each host, each cabled to one of the array's
   ports/controllers. Pass each HBA through to the local HexArch VM (PCI passthrough, step 3).
   Both VMs see the same disks at the same time; failover is purely software.
2. **One Proxmox host (lab / small sites).** One HBA in the host. PCI passthrough can only attach it
   to one VM at a time, so on failover you move it: `qm set <old> --delete hostpci0` on the fenced
   VM, `qm set <new> --hostpci0 ...` + reboot, or put the `qm set` in your own fence script. Treat
   this as a manual-failover setup (planned switchovers work fine; unplanned failover needs a person
   or a custom fence script).

SATA disks in the hosts work the same way for a lab (pass the SATA controller or use virtio-blk
`qm set <vmid> --scsiN /dev/disk/by-id/...`). Real deployments should use the HBA passthrough so the
VM sees raw disks and SMART data.

## 3. Step by step

### 3.1 Create the VMs (on each Proxmox host)

`packaging/multivm/proxmox-create-vms.sh --dry-run` prints the exact `qm` commands; run it without
`--dry-run` on the Proxmox host to execute them. Defaults:

- hx-a: VMID 101, hx-b: VMID 102; 4 cores, 8 GB RAM, 40 GB system disk on local-lvm, Debian 12
  guest, one virtio NIC on your LAN bridge (vmbr0), QEMU guest agent enabled.
- Install a minimal Debian 12 (or Ubuntu 24.04) in each: openssh-server, curl, jq, ntfs-3g,
  postgresql, smartmontools. Static IPs, e.g. hx-a .11, hx-b .12, VIP .50 (all in the same subnet).

### 3.2 PCI passthrough of the SAS HBA (once per host)

On the Proxmox host:

```
# /etc/default/grub:  GRUB_CMDLINE_LINUX_DEFAULT="quiet intel_iommu=on iommu=pt"   (amd_iommu=on for AMD)
update-grub
printf 'vfio\nvfio_iommu_type1\nvfio_pci\nvfio_virqfd\n' >> /etc/modules
update-initramfs -u -k all && reboot
lspci -nn | grep -i sas        # note the address, e.g. 03:00.0
qm set 101 --hostpci0 03:00.0,pcie=1     # on host 1; on host 2 use its own HBA address and VMID 102
```

In the VM, `lspci` shows the HBA and `lsblk`/`smartctl -a` sees the disks. (Untested here: written
from the Proxmox PCI passthrough documentation.)

### 3.3 Give the disks stable mount points (each VM, same layout)

```
sudo mkdir -p /srv/hexarch/disks/bay01 ...     # one empty directory per disk you will use
ls -l /dev/disk/by-path/                        # pick stable names; do NOT use /dev/sdX
sudo nano /etc/hexarch/ha-disks.map            # created by the installer; one "device mountpoint" pair per line:
# /dev/disk/by-path/pci-0000:03:00.0-sas-phy0-lun-0  /srv/hexarch/disks/bay01
# ...
```

**Do not add the shared disks to /etc/fstab with auto mounts.** The installer writes `noauto`
entries only as documentation. The disks are mounted by HexArch itself, through
`ha_mount_command`, at the one moment a node legitimately becomes active.

### 3.4 Install HexArch on both VMs

Copy the unpacked release folder to each VM, then (as root, in that folder):

```
# on hx-a (the first active node):
sudo HEXARCH_ADMIN_PASS='<strong password>' \
  ./packaging/multivm/install-ha-node.sh --role active --node-id hx-a \
  --vip 192.168.10.50/24 --vip-iface eth0 --peer http://192.168.10.12:8443

# on hx-b (the standby):
sudo HEXARCH_ADMIN_PASS='<same strong password>' \
  ./packaging/multivm/install-ha-node.sh --role standby --node-id hx-b \
  --vip 192.168.10.50/24 --vip-iface eth0 --peer https://192.168.10.11:8443 \
  --fence 'ssh -i /root/.ssh/hexarch-fence -o BatchMode=yes -o ConnectTimeout=5 root@192.168.10.2 qm stop 101 --skiplock'
```

The script: runs the normal installer (PostgreSQL local, systemd unit, config), sets the node role,
the VIP settings, the mount/unmount hooks (`ha_mount_command` / `ha_umount_command` calling
`/usr/local/lib/hexarch/ha-disks.sh`), the peer URL and the fence command, installs `ha-disks.sh`
and a starter `ha-disks.map`, creates the administrator from `HEXARCH_ADMIN_PASS`, and starts the
service. `--fence` is required on the standby if you want automatic failover; omit it for
manual-only operation.

### 3.5 Fencing: give hx-b a way to stop hx-a's VM

SSH variant (simplest): on hx-b as root `ssh-keygen -t ed25519 -f /root/.ssh/hexarch-fence`, then on
the Proxmox host add the .pub to `/root/.ssh/authorized_keys`. Test once:
`ssh -i /root/.ssh/hexarch-fence root@192.168.10.2 qm status 101`.
API variant: create a Proxmox API token with VM.PowerMgmt on the guest and use
`curl -k -H 'Authorization: PVEAPIToken=user@pam!token=SECRET' -X POST https://HOST:8006/api2/json/nodes/NODE/qemu/101/status/stop`.
Either command is exactly what you pass as `--fence`. (Untested here; test it by hand before relying
on it.)

Enable automatic failover on the standby (optional, off by default):

```
sudo hexarch setting set ha_auto_takeover true --config /etc/hexarch/config.json
sudo systemctl restart hexarch
```

### 3.6 First content (on hx-a)

Open https://192.168.10.11:8443, sign in, let the wizard scan the disks, initialize them, create
your sets. Upload one test file. The VIP (192.168.10.50) appears on hx-a within 5 seconds
(`ip addr` / `GET /api/v1/ha/vip`). From now on use https://192.168.10.50:8443.

### 3.7 Prove it works

On any machine with the release binary (a third VM, or hx-b itself):

```
export HEXARCH_VERIFY_PASS='<the admin password>'
hexarch verify-ha -a https://192.168.10.11:8443 -b https://192.168.10.12:8443 \
  -vip https://192.168.10.50:8443 -user admin -switchover
```

This signs in on both nodes, checks exactly one is active, uploads a file through the VIP, then runs
a real planned switchover and switch-back: release on A, B mounts the disks via `ha-disks.sh`,
takes over, restores users/settings from the snapshot, replays the manifests, re-reads the file,
writes a new one, the VIP moves to B, then the same back to A. `SUMMARY ... fail=0` and the
`REPORT-SHA256` line are the evidence; the full report lands in `hexarch-ha-report.txt`.

Then the unplanned case (do this once, during commissioning): `qm stop 101 --skiplock` on the
Proxmox host with hx-b watching (or wait for `ha_auto_takeover`). hx-b fences (the same `qm stop`,
harmless), mounts, takes over, and the VIP moves. Fail back later with a planned switchover.

## 4. How the HA installation actually works (the moving parts)

**Planned switchover** (maintenance, failback):
1. `POST /api/v1/ha/release` on the active node: uploads drain (30 s grace), the node freezes
   writes, writes a final catalog snapshot to the disks, marks every disk's metadata "unowned",
   runs `ha_umount_command` (the disks unmount), and drops to standby. The VIP leaves within 5 s.
2. `hexarch takeover` / the Take over button / `POST /api/v1/ha/takeover {"confirm":"RELEASED"}` on
   the standby: runs the fence command if one is set (a `qm stop` against a released node is a
   no-op success) or accepts the `RELEASED` confirmation, then runs `ha_mount_command`, scans the
   disks, takes ownership with a new epoch, restores the snapshot if its catalog is empty or stale,
   replays manifests, unfreezes and picks up the VIP.

**Unplanned failover** (VM hung, host dead):
1. The standby notices the peer failing health checks (`ha_peer_url`, `ha_peer_failures` x 5 s).
2. It runs `ha_fence_command`. If the fence fails or is missing it raises an alert and does
   nothing; this is the split-brain protection.
3. With the peer fenced, it mounts the disks and takes over as above (fence replaces the
   `SERVER-OFF` confirmation).

**Epoch fencing** is the last line of defence: every disk's metadata carries the epoch of the node
that owns it. If the old node ever comes back and tries to write, it sees a newer epoch on the
disks, freezes itself and raises `ha.epoch`. A stale node cannot silently resume.

**What the standby has before takeover**: the software, the config, the settings you set at install
(VIP, hooks, fence), and its own (stale) catalog. Users and settings come back from the snapshot on
the disks at takeover when its catalog is empty; if you changed settings on the active node after
installing the standby, set them on the standby too (`hexarch setting set`), or they revert to the
snapshot values at takeover.

**What is NOT replicated**: the catalog between takeovers (by design; manifests + snapshot rebuild
it), audit rows written after the last snapshot (they stay in the old node's database; the chain on
the disks' manifests is unaffected), and the disks' contents themselves (they are the same physical
disks).

## 5. Split-brain rules (read before you need them)

1. Never run both nodes as active with the disks mounted. If you are unsure, power one VM off first.
2. Never change the fstab `noauto` on the shared disks, and never mount them by hand on the standby
   "to check something"; read them on the active node, or take over properly.
3. Never give a node a fence command that does not actually stop the peer's writers. `qm stop` of
   the peer VM, or powering off the array port, are real fences; "ping it" is not.
4. After any unplanned failover, do not start the old VM until you have checked it boots into
   standby / takeover-required (it will, because of the epoch on the disks) and resynced its
   config. Then fail back planned.
5. Keep both nodes on the same HexArch version; upgrade the standby first, then switch over and
   upgrade the old active.

## 6. Day-2 operations

- **Replace a failed standby**: install a fresh VM with `install-ha-node.sh --role standby`, same
  node-id and settings. Nothing is copied from the old standby.
- **Catalog snapshots**: `catalog_backup_hours` (default 6) and `catalog_backup_copies` control how
  fresh the on-disk snapshot is; that bounds takeover time and how far audit catch-up must reach.
  Lower it to 1-2 h on busy systems.
- **Health**: `GET /api/v1/ha` on either node; `packaging/multivm/ha-check.sh` is a cron-friendly
  wrapper that fails loudly if not exactly one node is active.

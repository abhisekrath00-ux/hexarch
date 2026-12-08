# High availability: VIP, time sync and failover

## Model
Two servers, one archive. The disks (a shared SAS array, or JBOD moved by hand) belong to ONE active node at a time. The active node holds a floating service address (VIP). Clients use the VIP only.

## Built-in VIP manager (v1.11.0)
Every 5 seconds each node reconciles its interface with its role:
- active and ready: the VIP is added with `ip addr add` and announced with `arping -U` (if installed)
- standby, frozen for switchover or not ready: the VIP is removed
Settings: `ha_vip_cidr` (for example `192.168.10.50/24`), `ha_vip_iface` (Linux interface name such as `eth0`, Windows adapter alias from `Get-NetAdapter` such as `Ethernet`). Linux: needs root or `NET_ADMIN`; address announced with `arping -U` when present. Windows (since v1.20.0): the service runs as an administrator and the address is added with `New-NetIPAddress` / removed with `Remove-NetIPAddress`; Windows announces the move itself. `GET /api/v1/ha/vip` shows the state. The Windows path is untested on real Windows.

## Disk mounts (v1.19.0)
The shared disks must never be auto-mounted by the OS (fstab `noauto`): a standby that mounts the
shared NTFS disks can corrupt them. Set `ha_mount_command` and `ha_umount_command` and HexArch
mounts the disks itself at takeover (only after the peer is fenced or you confirm RELEASED) and
unmounts them at release. `packaging/multivm/ha-disks.sh` is a ready-made hook. docs/PROXMOX-HA.md
has the full setup.

## Automatic failover (off by default)
Set `ha_auto_takeover=true`, `ha_peer_url`, `ha_peer_failures` (default 3 checks, 5 s apart) and a `ha_fence_command` on the STANDBY node. The standby takes over only when all are true: the peer failed N health checks in a row, a fence command exists, and the fence command succeeds. Without a fence command it raises an alert and does nothing (split-brain protection). The fence command must really cut power or storage access to the old node, for example a PDU or IPMI call. HexArch does not ship one because it is site specific.
Disks must be visible to both nodes (dual-ported SAS). With manual JBOD plug-over, use the manual takeover on the HA page.

## keepalived alternative
`GET /api/v1/ha/keepalived?priority=150&state=MASTER` returns a config using VRRP and `/api/v1/ready` as the health check. Use it INSTEAD of the built-in manager.

## Time sync
Cluster nodes must agree on time (audit logs, epochs, TLS). Options:
1. Built-in SNTP server and client (Time page). Node A serves, node B uses A.
2. `container/docker-compose.ha.yml` adds a chrony container. The Time page can generate a matching chrony config (`ChronyConf()`).
Drift above `time_drift_warn_ms` raises an alert.

## Test status
Tested: VIP add/remove follows the role and is idempotent; bad address refused; auto failover waits for the threshold, refuses without a fence command, resets when the peer returns; keepalived config content. All with a fake command runner.
Tested since v1.19.0: a full planned switchover and back between two real server processes with two PostgreSQL catalogs (`tests/ha/two-node-local.sh` via `hexarch verify-ha -switchover`, 19 of 20, VIP skipped). Untested: real `ip`/`arping` on a VM, failover between two real VMs, real fence devices, the chrony container, Docker host networking.

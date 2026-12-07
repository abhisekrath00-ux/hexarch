# High availability: VIP, time sync and failover

## Model
Two servers, one archive. The disks (a shared SAS array, or JBOD moved by hand) belong to ONE active node at a time. The active node holds a floating service address (VIP). Clients use the VIP only.

## Built-in VIP manager (v1.11.0)
Every 5 seconds each node reconciles its interface with its role:
- active and ready: the VIP is added with `ip addr add` and announced with `arping -U` (if installed)
- standby, frozen for switchover or not ready: the VIP is removed
Settings: `ha_vip_cidr` (for example `192.168.10.50/24`), `ha_vip_iface` (for example `eth0`). Needs root or `NET_ADMIN`. Linux only. `GET /api/v1/ha/vip` shows the state.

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
Untested: real `ip`/`arping` on a VM, real two-node failover, real fence devices, the chrony container, Docker host networking.

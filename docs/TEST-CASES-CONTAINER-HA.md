# HexArch container-HA test cases (two Debian 12 servers + Docker)

Purpose: close the gaps the build sandbox cannot reach for the v1.21.0 primary
deployment: two real servers, real Docker, the real JBOD cabled to both, a real
VIP. Read docs/CONTAINER-HA.md first; it has the architecture and the commands.

Status: cases marked **auto** ran green in the sandbox on the v1.21.0 date in
CHANGELOG.md. The `replication-local.sh` cases ran against two real PostgreSQL 16
clusters and two real HexArch servers on one Linux machine; `two-node-local.sh`
adds 19 pass / 0 fail / 1 skip. Cases marked **manual** need your hardware and were
written without it; a failure can be a bug in HexArch or in these instructions.
Report both the same way.

## Simulation results (v1.21.1, two isolated nodes, real installers)

Every case except C2 ran in a two-machine simulation: two user+mount namespaces
as the "servers", real PostgreSQL 16 clusters, the real install and enable
scripts, a simulated JBOD (ext4 bind mounts instead of NTFS devices), a TCP
proxy as the VIP, and a script fence device. Four product bugs were found and
fixed before the passes below (replication user name in the scripts, ALTER
SYSTEM batching in enable-ha, TLS-verifying peer health check, restart role
amnesia); they are in the v1.21.1 changelog.

| ID | Sim result | Measured |
|---|---|---|
| C1 | PASS (after the script fixes above) | both install scripts RC 0 on fresh nodes |
| C2 | SKIP | needs the real offline bundle; not simulated |
| C3 | PASS | lag 0-0.18 s idle |
| C4 | PASS | 3 bays mounted on the active, 0 on the standby |
| C5 | PASS | standby sign-in + authed reads on the replica |
| C6 | PASS | pair-check all green |
| C7 | PASS | 50 MB through the VIP in 1.6 s |
| C8 | PASS | takeover 0.36 s; VIP moved in ~5 s; file byte-identical; audit intact |
| C9 | PASS | 8 MB write visible on the replica in < 4 s, lag 0 |
| C10 | PASS | pg_rewind rejoin 1.1 s, streaming as hexarch_s2 |
| C11 | PASS | switchover ack 0.37 s; VIP moved in 5.0 s; file verified |
| C12 | PASS | detection to fence+promote+mount+VIP+active ~15 s |
| C13 | PASS | ha.peer.down warning after 3 failed checks (~15 s); no takeover without fence |
| C14 | PASS | standalone with data -> enable-ha -> server 2; files/users/settings intact |
| C15 | PASS | fresh rescue node adopts the JBOD; catalog restored from the on-disk snapshot; users intact; audit chain verifies (180 records) |
| verify-ha -switchover | PASS | 21/21 checks, byte-identical reads both directions |

Not proven by the simulation (still manual): real NTFS disks and ntfs-3g, real
by-path devices, real Docker hosts, real NIC/VIP behavior, a real fence device,
the offline bundle (C2), and any soak.

## Rules for whoever runs the tests
1. Run the cases in order. Do not skip silently: mark `SKIP` and say why.
2. Paste the exact command and its complete output into the result file. Replace passwords with `***`.
3. `PASS` only when every "Pass when" line is true, otherwise `FAIL`, `BLOCKED` when a prerequisite failed.
4. Do not fix failures by changing settings unless the case says so; record any change you make.
5. Send back: the filled result table and the evidence block at the end.

## Part C. Two-server container HA (build per docs/CONTAINER-HA.md)

| ID | Kind | Steps | Pass when |
|---|---|---|---|
| C1 | manual | On each server (fresh Debian 12): run install-server1.sh on server 1, install-server2.sh on server 2, with the VIP, both IPs and the passwords from server 1's printout | Both `docker compose ps` show db + app + opensearch + chrony healthy; server 2's dashboard loads and reports it is a standby; no prompt was left unanswered |
| C2 | manual | Offline variant: repeat C1 using the offline bundle on USB with no internet route | Same result; apt was never reached (no network) |
| C3 | auto (replication-local.sh R1-R3) | On server 1: `GET /api/v1/ha/replication` | Shows server 2 streaming; replay lag under 1 s while idle |
| C4 | manual | Fill `ha-disks.map` on both servers from `ls -l /dev/disk/by-path/`; `docker exec hexarch-app-1 hexarch-ha-disks mount` on server 1 only | All bays mount under /srv/hexarch/disks on server 1; on server 2 the same command is NOT run and `findmnt` shows nothing mounted |
| C5 | auto (replication-local.sh R4) | Sign in to server 2's dashboard directly (its own IP) with the admin account | Sign-in works against the replica (read-only catalog); the dashboard shows the standby view; changing a shared setting is refused |
| C6 | auto (replication-local.sh R5-R7) | Dashboard wizard: High availability -> "Add a second server", enter server 2's IP | Checks pass (reachability, version, role, replication direction); the HA page shows the pair, the VIP and the replication card |
| C7 | manual | Upload a 1 GB file through the VIP URL; `GET /api/v1/ha/replication` on server 1 | File lands on the JBOD via the VIP; replication lag returns to < 1 s after the upload |
| C8 | auto (replication-local.sh R8-R11) + manual | Planned switchover from the dashboard ("Planned switchover") | Server 1 releases (unmount, VIP dropped), server 2 promotes + mounts + takes the VIP; the file from C7 downloads byte-identical through the VIP; `hexarch verify-audit` chain intact |
| C9 | auto (replication-local.sh R12) | After C8, write a new file through the VIP (now server 2) | It replicates back to server 1's PostgreSQL (reverse direction works) |
| C10 | auto (replication-local.sh R13-R14) + manual | Rejoin server 1: `pg_rewind` against server 2, fix its postgresql.auto.conf (port, primary_conninfo, slot), start as standby | Server 1 streams from server 2; its replication view shows replay catching up; the auto.conf gotcha in CONTAINER-HA.md was applied |
| C11 | auto (replication-local.sh R15-R17) | One-click failback from the dashboard ("Fail back to the other server") | Server 2 releases, server 1 takes over (promote, mount, VIP); VIP answers on server 1 again; audit chain intact; total downtime in seconds |
| C12 | manual | Unplanned failover: enable `ha_auto_takeover` + a real fence command on server 2, then pull server 1's power | Server 2 fences, promotes, mounts, holds the VIP and serves the C7 file; alert history shows the fence ran |
| C13 | manual | Without a fence command, pull server 1's power | Server 2 alerts and stays standby (no split-brain); after fencing by hand, `hexarch takeover` on server 2 completes the failover |
| C14 | manual | Standalone-to-HA upgrade: install one server standalone (hexarch-setup.sh), ingest files for a day, then run enable-ha-on-standalone.sh + install-server2.sh and pair via the wizard | Pre-existing files, users and settings all present; server 2 catches up; pair check green |
| C15 | manual | Manual cable-move fallback: shut both nodes down, move the JBOD cables to a third install (or a Windows node per docs/windows/HA-WINDOWS.md), `hexarch takeover` | Files, sets and users present; audit verifies; the container pair can later be rebuilt and rejoined |

## Evidence to send back
- The filled table (one row per case: PASS / FAIL / SKIP / BLOCKED and why).
- `docker compose ps` and `GET /api/v1/ha/replication` output from both servers after C1, C8 and C11.
- The HA page screenshot after the wizard (C6) and after failback (C11).
- Timings for C8 and C11 (release-to-VIP-back), for the RTO/RPO table in CONTAINER-HA.md.
- `hexarch verify-audit` output after C8, C11 and C15.

## Multi-node results (v1.22.3, 13 Dec 2026)

Run in the build sandbox on three isolated nodes: two nodes with real PostgreSQL 16
streaming replication (primary + hot standby, separate catalogs, separate data
directories, separate loopback addresses) and one standalone node with the embedded
catalog. No qemu/KVM exists in that sandbox, so these are isolated nodes on one
kernel, not virtual machines; the honest gap is a real hypervisor or real hardware.

| What | Result |
|---|---|
| Two-node replication: write, catalog lag, standby sign-in | PASS - file written in 49 ms, visible in the standby catalog after 20 ms, standby sign-in ok |
| Planned failover (release + promote + mount + takeover) | PASS - 51 ms + 155 ms = 206 ms total, mount hook ran, file byte-identical on the new node, audit chain intact |
| Rejoin of the old active, then one-click failback | PASS - rejoined as replica in 1.44 s, failback 197 ms, file written on the other node present afterwards |
| `hexarch verify-ha -switchover` | 19 pass, 0 fail, 1 skip (VIP: none configured in this rig) |
| Failover under load (`tests/ha/failover-under-load.sh`) | PASS - 4 writers, 32 x 2 MB uploaded while a switchover happened mid-load: 32/32 acknowledged files byte-identical afterwards, 0 problems, audit chains intact on both nodes |
| Unplanned failure: active node's PostgreSQL killed with immediate stop | PASS - survivor refused writes before confirmation (409), takeover with `confirm: SERVER-OFF` moved epoch 3 to 5, catalog catch-up applied 1 file, marker file byte-identical, all disks ONLINE, audit chain intact |
| Standalone node, embedded catalog, no peer | PASS - 4 MB upload and download byte-identical, `/ready` 200, audit chain intact |
| Go test suite (`go test ./...`) | PASS - all packages green |

The unplanned run also raised the expected `standalone.fail` warning: the check
correctly reported that the disk holds all 35 files but is formatted ext4, which a
Windows PC cannot read without extra software. The rig uses folders on ext4; a real
deployment uses NTFS, so the warning is the check doing its job, not a defect.

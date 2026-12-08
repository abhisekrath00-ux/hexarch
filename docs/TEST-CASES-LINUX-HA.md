# HexArch Linux and HA test cases

Purpose: close the gaps the build sandbox cannot reach: a real Linux server or VM, real disks, a
real network, and the two-node HA pair on Proxmox. The Windows cases live in
docs/windows/TEST-CASES.md; this document is the rest.

Status: cases marked **auto** ran green in the sandbox on the dates in CHANGELOG.md (two-node
suite: 19 pass / 0 fail / 1 skip with the VIP check skipped). Cases marked **manual** need your
hardware and were written without it; a failure can be a bug in HexArch or in these instructions.
Report both the same way.

## Rules for whoever runs the tests
1. Run the cases in order. Do not skip silently: mark `SKIP` and say why.
2. Paste the exact command and its complete output into the result file. Replace passwords with `***`.
3. `PASS` only when every "Pass when" line is true, otherwise `FAIL`, `BLOCKED` when a prerequisite failed.
4. Do not fix failures by changing settings unless the case says so; record any change you make.
5. Send back: the filled result table, `hexarch-verify-report.txt`, `hexarch-ha-report.txt`, and
   the evidence block at the end.

## Part L. Single node on real Linux

| ID | Kind | Steps | Pass when |
|---|---|---|---|
| L1 | manual | Install with `sudo ./install.sh --yes` on the target VM/server (docs/INSTALL.md) | Ends with the service running; `systemctl status hexarch` active; `hexarch config-check` has no `[ERROR]` and names PostgreSQL |
| L2 | auto | `hexarch selftest \| tee selftest-report.txt` | Last line `self-test: N passed, 0 failed` |
| L3 | auto | `HEXARCH_VERIFY_PASS='***' hexarch verify-install -url https://127.0.0.1:8443 -user admin -disk-dir /srv/hexarch/disks/bay99 -expect-version $(hexarch version \| awk '{print $2}') -out hexarch-verify-report.txt` | `SUMMARY ... fail=0`; S05 (PostgreSQL) and S13 are `PASS` |
| L4 | manual | Scan + init 3 real disks in the web page, create a 1:2 set, upload 3 files (one > 1 GB), download and `sha256sum` against the originals | Hashes identical; the file page shows the right copy count |
| L5 | manual | Unplug one member disk (or `umount` it), wait, download a file from that set, plug it back | Missing-disk alert, set DEGRADED, download intact; after return the set resyncs to healthy |
| L6 | manual | `hexarch release --config /etc/hexarch/config.json`, move the disks to a second install (or a fresh catalog), `hexarch takeover` | Files, sets, users present; `hexarch verify-audit` chain intact |
| L7 | manual | `smartctl -a` works on a disk; check the Disks page | SMART health and temperature shown for the real disk |

## Part H. Two-node HA on Proxmox (build per docs/PROXMOX-HA.md)

| ID | Kind | Steps | Pass when |
|---|---|---|---|
| H1 | manual | Create the VMs with `packaging/multivm/proxmox-create-vms.sh` and install both with `install-ha-node.sh` (active on hx-a, standby with `--fence` and `--peer` on hx-b) | Both services active; hx-b's web page says it is a warm standby; `/etc/hexarch/ha-disks.map` filled in on both |
| H2 | manual | `findmnt` on hx-b for every shared disk mountpoint | NOT mounted. `ip addr` on hx-b: no VIP. On hx-a: VIP present, disks mounted |
| H3 | auto | On any machine: `HEXARCH_VERIFY_PASS='***' hexarch verify-ha -a https://hx-a:8443 -b https://hx-b:8443 -vip https://VIP:8443 -user admin -switchover -out hexarch-ha-report.txt` | `SUMMARY ... fail=0` and H08/H09/H16 (VIP) are `PASS`, not `SKIP`. This runs the full planned switchover and back with a real file |
| H4 | manual | On hx-b: run the fence command by hand (it must report the peer VM stopped or already stopped) | The command exits 0; the peer VM is stopped; start it again after |
| H5 | manual | Unplanned failover: with auto takeover enabled on hx-b (`hexarch setting set ha_auto_takeover true`), `qm stop <hx-a> --skiplock` on the Proxmox host | Within ~`ha_peer_failures` x 5 s + mount time, hx-b is active, holds the VIP, serves the file written in H3. Alert history shows the fence ran |
| H6 | manual | While hx-b is active, try to start hx-a's VM again | hx-a comes up in takeover-required or standby and does NOT mount the disks or take the VIP (`findmnt`, `ip addr`, its HA page) |
| H7 | manual | Planned failback: release on hx-b, takeover on hx-a | hx-a active again, VIP back, the file written while hx-b was active is present (manifest catch-up) |
| H8 | manual | `packaging/multivm/ha-check.sh https://hx-a:8443 https://hx-b:8443 https://VIP:8443` from a third machine | Prints `OK`; run it again mid-switchover and confirm it fails loudly (exit 1) |
| H9 | manual | Power off the whole Proxmox host running the ACTIVE node (two-host setup) | Same outcome as H5: standby fences (the fence must handle the host being down: `qm stop` fails, so a host-down fence should be a power/device fence or the runbook's manual `SERVER-OFF` takeover) |

H9 note: `qm stop` on the peer's host cannot work when that whole host is down. For host-down
fencing use IPMI/PDU power control as `ha_fence_command`, or keep automatic failover off and take
over by hand with the `SERVER-OFF` confirmation after you have verified the host is down.

## Part S. Source-level suite (developers / CI)

| ID | Command | Pass when |
|---|---|---|
| S1 | `go vet ./... && go test -count=1 ./...` | 0 failures (85+ tests) |
| S2 | `HEXARCH_TEST_PG='postgresql://postgres:@/postgres?host=/tmp/pgdata' go test ./internal/api ./internal/core ./internal/ingest` | 0 failures against real PostgreSQL |
| S3 | `HX=/path/to/hexarch PGADMIN='postgresql://...' tests/ha/two-node-local.sh` | `SUMMARY pass=19 fail=0` (skip=1 without a VIP) |
| S4 | `bash -n packaging/multivm/*.sh && packaging/multivm/proxmox-create-vms.sh --dry-run` | No syntax errors; prints the qm plan |

## Result table (fill in)

| Case | Result | Evidence (command + full output, or file name) |
|---|---|---|
| L1..L7 | | |
| H1..H9 | | |
| S1..S4 | | |

## Evidence block

- HexArch version (`hexarch version`):
- OS and kernel on both VMs (`cat /etc/os-release`, `uname -r`):
- Proxmox version (`pveversion`):
- Disk layout (`lsblk`, the filled ha-disks.map):
- `SUMMARY` and `REPORT-SHA256` lines from both report files:

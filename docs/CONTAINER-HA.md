# HexArch two-server HA on Debian 12 + Docker

The primary production deployment: two bare-metal servers, each running the HexArch
container stack, with the JBOD (Seagate Exos 5U84) cabled to both. The catalog is
PostgreSQL with streaming replication from the active server to the standby, so the
standby always holds a live copy of the catalog. One floating HTTPS address (the VIP)
always points at the working server.

Status: the software side is tested in the sandbox with two real PostgreSQL clusters
and two real HexArch servers (see "Tested vs untested" at the end). Nothing here has
run on real servers, a real JBOD, or real Docker hosts yet.

## Architecture

```
            JBOD (Exos 5U84, per-drive SAS, no enclosure RAID)
              | 6 x mini-SAS HD (both servers plugged in at once)
   +----------+   +----------+
   | server 1 |   | server 2 |
   | hexarch  |   | hexarch  |   container: app + postgres:16 + opensearch + chrony
   |  ACTIVE  |-->| STANDBY  |   PostgreSQL streaming replication (active -> standby)
   +----------+   +----------+
        \              /
         VIP 192.168.10.50  <- one https address, held by whichever node is active
```

- **Active/standby.** Exactly one node is active: it holds the VIP, has the JBOD disks
  mounted, and serves reads and writes. The standby runs the full stack, answers its
  dashboard read-only, and never mounts the shared disks.
- **Catalog replication.** PostgreSQL streaming replication (physical, hot standby)
  carries every catalog change to server 2 in near real time. Files live on the JBOD
  disks themselves; only the catalog database replicates.
- **Shared disks, single writer.** Both servers are cabled to the JBOD, but only the
  active node mounts the disks (`ha-disks.map` + the mount hooks). The standby keeps
  them unmounted so two nodes can never write at once. Manual cable move to a second
  install remains a supported fallback (the v1.20.0 Windows path also stays shipped).
- **Fencing.** Automatic takeover requires a fence command (PDU, IPMI/Redfish) that
  really cuts the old node; without one, failover stays manual. HexArch does not ship
  a fence command because it is site specific.
- **VIP.** One floating address managed by HexArch (`ha_vip_cidr`, `ha_vip_iface`).
  It moves to the surviving node on takeover and back on failback. Users and clients
  only ever use `https://<vip>:8443`.

## Install: one command per server

Two scripts, one per server, each a single command on a fresh Debian 12 machine.
They install Docker (from the offline bundle first, apt as a fallback), get the
images, create the config, and start the stack. Both prompt for anything missing,
or take everything from environment variables for a non-interactive run.

Getting the HexArch image needs no registry, no prebuilt download and no extra
account. In this order, the script uses:

1. an image already present on the machine (`docker images | grep '^hexarch:'`);
2. the offline bundle in `/opt/hexarch-offline/images/` when it is there;
3. `HEXARCH_IMAGE_URL` if you set it, pointing at a `docker save` tarball
   (`.tar` or `.tar.gz`) - this is how a published image asset would be used;
4. otherwise it clones the public source at the release tag
   (`HEXARCH_REPO`, default `https://github.com/abhisekrath00-ux/hexarch`,
   ref `HEXARCH_SRC_REF`/`v$HEXARCH_VERSION`) and runs `docker build` on this
   server. That takes a few minutes, once, and needs internet for the base images.

Both scripts can be fetched and run in one paste:

    curl -fsSL -o /tmp/hx1.sh https://raw.githubusercontent.com/abhisekrath00-ux/hexarch/v1.22.2/packaging/ha/install-server1.sh && sudo bash /tmp/hx1.sh

They are fetched to a file first because the prompts need a terminal. With all the
environment variables set, `curl ... | sudo bash` works too.

Server 1 (primary):

    sudo bash packaging/ha/install-server1.sh

    # non-interactive:
    sudo MY_IP=192.168.10.11 PEER_IP=192.168.10.12 \
         VIP_CIDR=192.168.10.50/24 VIP_IFACE=eth0 \
         HEXARCH_ADMIN_PASS='***' HEXARCH_REPL_PASS='***' \
         bash packaging/ha/install-server1.sh

It prints three secrets exactly once: the replication password, the peer token, and
the database password. Server 2 needs all three.

Server 2 (standby):

    sudo bash packaging/ha/install-server2.sh

    # non-interactive:
    sudo MY_IP=192.168.10.12 PRIMARY_IP=192.168.10.11 \
         VIP_CIDR=192.168.10.50/24 VIP_IFACE=eth0 \
         HEXARCH_REPL_PASS='***' HEXARCH_PEER_TOKEN='***' HEXARCH_DB_PASS='***' \
         bash packaging/ha/install-server2.sh

It copies the catalog with `pg_basebackup` (slot `hexarch_s2`) and starts PostgreSQL
as a hot standby. The admin password is the one set on server 1; it arrives through
replication.

Offline-capable: point the scripts at the HexArch offline bundle on a USB stick and
no internet is needed (see docs/CONTAINERS.md for building the bundle). Without the
bundle, the server needs internet once, to build the image from the public source.

After both are up:

1. Fill in `/opt/hexarch/ha-disks.map` on both servers (next section).
2. Open `https://<server1>:8443`, dashboard -> High availability -> "Add a second
   server". Enter server 2's IP. The wizard checks reachability, version, role and
   replication direction through the pairing API and confirms the pair. Realistic
   boundary: HexArch cannot SSH into a fresh machine, so install-server2.sh does the
   machine setup; the wizard verifies and pairs what the scripts built.
3. The HA page shows the VIP, replication health (lag, replay state), and the
   switchover / failback buttons. Users should bookmark the VIP URL, not a server's.

## ha-disks.map: which JBOD disk is which

`/opt/hexarch/ha-disks.map` (mounted read-only into the container as
`/etc/hexarch/ha-disks.map`) maps bay names to stable device paths, one per line:

    # bay  device
    bay01  /dev/disk/by-path/pci-0000:3b:00.0-sas-phy0-lun-0
    bay02  /dev/disk/by-path/pci-0000:3b:00.0-sas-phy1-lun-0

Find the paths with `ls -l /dev/disk/by-path/`. Use by-path (or by-id) names, never
`/dev/sdX`: letter assignment changes across reboots and across the two servers.
The map must list the same bays on both servers; the device paths can differ per
server because the SAS topology differs. `hexarch-ha-disks mount` (the container's
`container/ha-disks.sh`, run by the `ha_mount_command` hook at takeover) mounts each
listed disk under `/srv/hexarch/disks/<bay>` with ntfs-3g; `hexarch-ha-disks umount`
(run at release) unmounts them. The standby must stay unmounted at all times; the
map is only read by the hooks, so an idle standby never touches the disks.

## Standalone first, HA later

A single HexArch server is fully independent: install it standalone
(`container/hexarch-setup.sh`, or install-server1.sh alone), use it for as long as
you like. No peer, replica, VIP or fence config is needed, and nothing in normal
operation depends on a second node (covered by `TestStandaloneMode`: full
disk/set/upload/read workflow with no HA configuration present).

When you are ready for HA, add it without reinstalling:

    sudo HEXARCH_REPL_PASS='***' PEER_IP=192.168.10.12 \
         bash packaging/ha/enable-ha-on-standalone.sh

This creates the replication user and slot on the existing server and opens its
pg_hba to the second server. Then run install-server2.sh on the new machine and
pair from the dashboard wizard. Existing data, users and settings carry over; the
catalog reaches server 2 through the base backup and replication.

## Failover and failback runbook

Planned switchover (maintenance on the active node):

1. Dashboard -> High availability -> "Planned switchover", or on the active node:
   `hexarch release --config /opt/hexarch/config.json`. The active node stops
   writing, runs the umount hook, drops the VIP, and marks the disks released.
2. On the standby: `hexarch takeover --config /opt/hexarch/config.json`. It runs the
   promote hook (PostgreSQL becomes read-write), mounts the disks, takes the VIP,
   and serves. Because the standby's catalog is a live replica, nothing is rebuilt
   from disk snapshots; the catalog is current to the last replicated change.

Unplanned failover (active node dies): with `ha_auto_takeover=true` and a working
`ha_fence_command` on the standby, the standby fences the dead node, promotes,
mounts, and takes the VIP automatically. Without a fence command it raises an alert
and waits for a human (split-brain protection). Manual: fence the old node yourself,
then `hexarch takeover` on the standby.

One-click failback (return to the repaired server, the default flow):

1. Repair server 1, boot it, start the stack. Its PostgreSQL must rejoin as a
   standby of the new active (server 2). Usually that is `pg_rewind` against
   server 2, then start; see the rewind gotcha below.
2. When server 1's replica has caught up, click "Fail back to the other server" on
   the dashboard (or `hexarch switchover` / `hexarch failback`). The current active
   releases (stops writing, unmounts, drops the VIP) and calls the peer over the
   peer-token-authenticated API; server 1 promotes, mounts, takes the VIP. One
   click, seconds of downtime.
3. After failback, server 2 follows the new primary automatically (its recovery
   configuration already points at server 1's address family; check
   `GET /api/v1/ha/replication` on both).

Automatic failback is OFF by default (`ha_auto_failback` unset). To enable it on
the preferred node: set `ha_auto_failback=true`, a `ha_rejoin_ready_command` that
exits 0 only when the rejoined replica has caught up (for example a `psql` lag
check), and optionally `ha_auto_failback_delay_sec` (default 300) so a flapping
pair does not bounce the VIP. These are node-local settings: put them in
`node_settings` in that server's config.json, not in the shared settings table
(the shared table replicates, so a node-specific hook there would run on both).

### pg_rewind gotcha (learned by the test suite)

`pg_rewind` copies the source's `postgresql.auto.conf` onto the rewound node. That
file carries the source's own `port`, `primary_conninfo`, and replication slot
references, so a rewound node started as-is will try to listen on the wrong port
and replicate from itself. Before starting the rewound node, reset its
`postgresql.auto.conf` (port, `primary_conninfo` pointing at the active node,
`primary_slot_name`) and touch `standby.signal`. `tests/ha/replication-local.sh`
does exactly this and is the reference recipe.

## RPO and RPO-0 option

Default is asynchronous streaming: a crash can lose at most the last few
milliseconds of catalog changes (measured lag ~20 ms locally). File bytes on the
JBOD are written synchronously by the active node and are unaffected. To make the
catalog loss zero, enable synchronous replication on server 1:

    ALTER SYSTEM SET synchronous_standby_names = 'FIRST 1 (hexarch_s2)';
    SELECT pg_reload_conf();

Cost: every catalog write waits for the standby to confirm, so ingest latency rises
with network latency; if the standby is down, writes block. For an air-gapped pair
on one switch, the added latency is small; the choice is the operator's.

Measured vs estimated (measured: `tests/ha/replication-local.sh`, two PostgreSQL 16
clusters on one machine; estimated: two real servers on one LAN):

| Quantity | Measured (local) | Estimated (real pair) |
|---|---|---|
| Catalog replication lag (RPO) | ~19-28 ms | < 1 s idle |
| Planned release (stop writing, unmount, VIP drop) | ~52-57 ms | seconds |
| Promote + mount + takeover on standby | ~154-159 ms | 10-60 s (real disk mounts) |
| Total planned failover | ~209-214 ms | 1-5 min |
| Rejoin (pg_rewind) + catch-up | ~1.3-1.5 s (small catalog) | minutes, catalog-size dependent |
| One-click failback (both directions) | ~202-218 ms | 1-5 min |

Treat the local numbers as proof of the mechanism, not of the real timings.

Two-machine simulation (v1.21.1): the full path was also run on two isolated
nodes (separate namespaces, real PostgreSQL 16 clusters, the real install
scripts, a simulated JBOD and VIP). Measured there: planned takeover 0.36 s,
VIP move ~5 s, one-click failback VIP move 5.0 s, unplanned kill with automatic
takeover armed: fence + promote + mount + VIP + active in ~15 s from detection
(3 health checks at 5 s). `verify-ha -a ... -b ... -vip ... -switchover` passes
21/21, including byte-identical reads across both switchover directions.

## Restart and shutdown behaviour

- A node that took over stays active across restarts: takeover and release
  persist the role node-locally (`ha-mode.json` in the data dir). At boot the
  node resumes active only when the catalog epoch still matches, the local
  catalog is not a replica, and the peer answers "not active". Any doubt (peer
  unreachable or active) leaves the node standby with an alert; take over again
  from the High availability page if appropriate.
- A node that boots active re-runs `ha_mount_command` (the hook must be
  idempotent; the shipped `hexarch-ha-disks` is), so a host reboot brings the
  JBOD mounts back. If the check then finds the disks belong to another server
  (for example a rescue install adopted them), it unmounts them again and the
  node demands a takeover instead of running degraded.
- On a replica standby the catalog is read-only, so alerts cannot persist
  there; they still go to the log and to the configured notification channels
  (deduped on the repeat window). After takeover they persist normally.
- With `ha_auto_takeover` off (the default), a standby whose peer failed
  `ha_peer_failures` health checks raises a `ha.peer.down` warning. With it on,
  the same checks drive the fence + takeover. The health check skips TLS
  verification for the same reason as the other peer calls: the shared peer
  token, not the self-signed certificate, is the credential.

## Security notes

- `peer_token` authenticates the node-to-peer calls (`/ha/peer-status`,
  `/ha/peer-takeover`, `/ha/peer-release`) via the `X-HexArch-Peer` header. Keep it
  secret; it is generated once by install-server1.sh and lives only in the two
  config.json files (mode 600).
- Peer HTTPS uses the nodes' self-signed certificates; the peer client skips TLS
  verification by design, because the shared secret token is the credential. Put the
  pair on a trusted network or add real certificates.
- The app container runs privileged (or with SYS_ADMIN + a devices pass-through):
  the mount hooks must mount the JBOD disks from inside the container. That is the
  reason, and the only reason, for the elevated mode.
- PostgreSQL listens on each server's own IP for replication only, plus localhost
  and the docker network for the app; pg_hba.conf is written by the scripts with
  scram-sha-256 and /32 host rules.
- The replication password, peer token and DB password are printed once at install.
  Store them in your password manager; they are not recoverable later.

## Tested vs untested

Tested in the sandbox (v1.21.0): the full replication suite
`tests/ha/replication-local.sh` on two real PostgreSQL 16 clusters (lag, standby
sign-in on the replica, planned failover with a byte-identical file after takeover,
audit-chain intact, reverse replication, pg_rewind rejoin, one-click failback); the
two-process suite `tests/ha/two-node-local.sh` (19 pass / 0 fail / 1 VIP skip);
standalone mode and the standalone-to-HA helper (`TestStandaloneMode`,
`enable-ha-on-standalone.sh` logic); the HA dashboard page and wizard (browser run,
screenshots); both install scripts pass `bash -n` and shell review.

Tested in the two-machine simulation (v1.21.1): both real install scripts end to
end on fresh nodes (C1), replication health both views (C3), disk map and mount
discipline (C4), the pair-check wizard (C6), upload through the VIP (C7), planned
switchover with byte-identical reads and intact audit (C8), write-then-replicate
(C9), pg_rewind rejoin (C10), one-click failback (C11), unplanned kill with and
without automatic takeover armed (C12/C13), standby sign-in on the replica (C5),
standalone-to-HA upgrade on a node holding data (C14), and the cable-move/site-loss
rescue onto a fresh node with catalog restore from the on-disk snapshot, users
intact, and the audit chain verifying (C15). `verify-ha -switchover` passes 21/21.
The simulation uses ext4 bind mounts for the JBOD, a TCP proxy for the VIP, and a
script fence device; see docs/TEST-CASES-CONTAINER-HA.md for the per-case table.

Untested: real servers, a real JBOD with real by-path devices, real Docker hosts,
the offline bundle path, ntfs-3g mounts of the real NTFS disks, a real VIP on a real
NIC pair, a real fence device, and any multi-hour soak. These are the manual cases
in docs/TEST-CASES-CONTAINER-HA.md.

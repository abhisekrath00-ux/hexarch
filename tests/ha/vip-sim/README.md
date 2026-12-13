# VIP check without root: shimmed floating address

`rig.sh` builds a two-node rig (real PostgreSQL streaming replication, two HexArch nodes)
and runs `hexarch verify-ha -switchover -vip ...` with the floating address **simulated**:

- `ip.template` is installed as `ip` earlier in PATH for each node. HexArch issues its
  normal `ip addr add|del|show` commands; the stand-in records them in `ip.log`, reports
  the address as held only while that node holds it, and steers the proxy.
- `proxy.py` listens on 127.0.0.1:18500 (the "VIP") and forwards to whichever node
  currently holds the address, so the address really does follow the active node.

What this proves: HexArch adds the address when a node becomes active, removes it when it
releases, and the service is reachable through the floating address across a switchover
and back. What it does not prove: a real address on a real NIC, gratuitous ARP, switch
behaviour, or the Windows VIP path. Those stay on the untested list.

Run it in a sandbox with a PostgreSQL 16 install (PGBIN) and a built `hexarch` at /tmp/hx:

    PGBIN=/usr/lib/postgresql/16/bin bash tests/ha/vip-sim/rig.sh

Last run (v1.22.3, 13 Dec 2026): verify-ha 22 pass, 0 fail, 0 skip - the two VIP checks
(H08 "VIP answers", H16 "VIP moved to the new active node") pass against the shimmed
address. Nothing was skipped.

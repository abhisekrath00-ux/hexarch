# Offline upgrade with rollback

Works with no internet. You need the release package, `SHA256SUMS` and `SHA256SUMS.sig` in the same folder.

    hexarch upgrade -package hexarch-1.12.0-linux-amd64.tar.gz -verify-only      # check only
    sudo hexarch upgrade -package hexarch-1.12.0-linux-amd64.tar.gz \
         -restart 'systemctl restart hexarch' -health http://127.0.0.1:8080/api/v1/health

What it does, in order, and stops at the first failure:
1. Verifies the ed25519 signature of SHA256SUMS (public key is built into the binary, or give `-pub FILE`) and the package checksum.
2. Unpacks the new binary and runs it (`version`) to prove it starts on this machine.
3. Backs up the catalog (`hexarch backup`). If that fails nothing is changed. `-skip-backup` turns it off (not recommended).
4. Keeps the current binary as `hexarch.rollback`, installs the new one, restarts the service.
5. Waits up to 60 seconds for the health URL. If the restart or the health check fails, the old binary is put back and the service is restarted again.
Catalog schema changes are forward only and run when the new version starts, so keep the catalog backup from step 3 if you must go back across a schema change.

For containers: load the new image from the offline bundle and run `docker compose up -d`; the database volume is kept. Back up first.

## Tested
Signature, checksum and tamper detection, wrong key, swap, rollback on failed restart, rollback on failed health, stop on failed backup: unit tests (`internal/upgrade`). A real package upgrade with a forced unhealthy result rolled back correctly on Linux.
## Untested
Windows service upgrade, a real systemd restart, a real schema migration rollback.

## One-script deployment
`deploy.sh` (in every Linux package) runs: integrity, preflight, self-test (`hexarch selftest`), deploy (installs Docker if missing, from `docker-offline/` or the distribution), verify. It stops at the first failed stage.

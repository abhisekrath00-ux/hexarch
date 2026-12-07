# Disaster recovery

Each scenario: what survives, what to do, how to check.

## 1. One disk fails
Data is on the other copies of its set. Alert `disk.failed`. A hot spare is used automatically if one exists. Otherwise insert a new disk, initialise it, and replace the failed one (Disks page). A rebuild job copies the files back and verifies hashes. Time: about 27 hours for a 24 TB disk at full speed, 44 hours at the default 150 MB/s cap.
Check: Jobs page shows the rebuild done, set state returns to HEALTHY.
Risk: a P1 set (2 copies) has one copy until the rebuild ends. Use P2 (3 copies) for important data.

## 2. The server dies, the JBOD is fine (planned or unplanned move)
1. Power the failed server OFF (this is the fence: two servers must never mount the same JBOD).
2. Connect the JBOD to the standby or a new server, mount the disks.
3. Install HexArch (same or newer version). In the menu or CLI run `hexarch takeover`. Type `SERVER-OFF` only when step 1 is true.
4. HexArch reads the manifests, bumps the epoch, and rebuilds the catalog if no snapshot is newer. Writes unfreeze.
5. Check: `hexarch status`, search for a known file, open it, run a scrub of one set.
Planned move: on the old server run `hexarch release` first. It flushes, writes the final manifests and says it is safe to unplug.

## 3. The catalog database is lost, disks fine
`hexarch rebuild-catalog` rebuilds every file record from the per-disk manifests. Users, roles, settings and the audit log are not on the disks: restore them from the latest catalog snapshot (kept on each disk under `_ARCHIVE/catalog-backup` and on the backup drive under `catalog/`) or recreate users by hand. Rebuild first, then restore settings.

## 4. A whole set is lost (all disks of a set)
Files of that set exist only on the backup drive (INTEGRATIONS.md, Backup). Replace the disks, create the set, then `POST /api/v1/backup/restore/{file id}` for each file, or copy `Data/` back to a new set and run `rebuild-catalog`. Verify with a scrub.

## 5. Ransomware or operator error
Versions are kept on overwrite and deleted files go to trash for `trash_days`. Restore from the file page (Versions, Trash). Disable the network ingest endpoints first. The backup drive should be unplugged between runs.

## 6. Site loss
Only the backup drive taken off site survives. Keep one rotated off site. Keep the data key and BitLocker recovery keys escrowed (Security page) in a second place: encrypted files cannot be read without the data key.

## Practice
Run scenario 2 and scenario 3 on a test server twice a year. Record the time taken. The acceptance steps are in ATP.md.

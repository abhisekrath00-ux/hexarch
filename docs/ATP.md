# Acceptance test plan

Run on a clean server with the delivered package. Tick each line, note the date and the person.

| # | Test | Expected | Result |
|---|---|---|---|
| 1 | Run `hexarch-setup.sh --check`, then without `--check` | Missing items listed and installed; stack healthy | |
| 2 | Open the UI, create the first admin | Dashboard shows | |
| 3 | Network and time: set the static address, Confirm | Page answers on the new address. Try Apply without Confirm: old address returns after 90 s | |
| 4 | Initialise 4 NTFS disks, create one P1 and one P2 set | Sets HEALTHY. A non-NTFS disk is refused | |
| 5 | Create 9 standard users and 1 custom role; sign in as each | Permissions match the role; a standard user cannot open Users | |
| 6 | Upload 1 GB over HTTPS, 1 file by SFTP, 1 by FTPS | All in catalog under date and device folders | |
| 7 | Download with a byte range; download 3 files as ZIP | Correct bytes; ZIP opens | |
| 8 | Search by name, typo, tag, document text | Hits found; OpenSearch answers (Integrations page). Stop OpenSearch: search still works and an alert appears | |
| 9 | Pull one disk of a P2 set | Alert; files still readable; replace disk; rebuild finishes; hashes verified | |
| 10 | Damage one stored copy (edit a byte) and run a scrub | Damage found and repaired from another copy | |
| 11 | Backup to the external drive; Verify | Backup ok; verify shows 0 bad. Damage a backup file: verify reports it | |
| 12 | JBOD move: Release on server A, power off, mount on B, Takeover | B shows all files; writes work; A cannot take disks back without takeover | |
| 13 | Delete the catalog database, run `rebuild-catalog` | All files back; users restored from snapshot | |
| 14 | Time: switch to ntp mode with an unreachable server | Alert `time.unreachable`; switch back to host | |
| 15 | Over-temperature test (simulate with a low `host_temp_crit_c`) | Warning, then safe shutdown after 3 readings (use a test `shutdown_command`) | |
| 16 | Mount a disk on a Windows PC | Folders and files open normally, names intact | |
| 17 | Reports: audit CSV and compliance report | Download; audit chain intact | |
| 18 | Webhook to a test receiver; API key (read) | Signed event arrives; read key cannot write | |
| 19 | `hexarch diagnose` | Bundle created, no passwords inside | |
| 20 | Throughput: 200 Mbps sustained write from a client for 10 minutes | No errors | |

Tests 9, 10, 12, 13, 16, 20 need real hardware. Automated tests cover the same logic on simulated disks (TESTING.md).

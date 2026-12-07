# Pull one disk, plug it into Windows, get everything (RFP 1.C.6)

**Promise:** take any ONE disk out of a set, connect it to a Windows PC, and open it in File Explorer. You see a normal folder tree with every file of that disk's set, real names, capture dates, older versions, and no software or database needed.

## How it is built
- Every disk of a set holds a complete copy (no striping, no parity, nothing split across disks). A 1:1 set has 2 identical disks, a 1:2 set has 3.
- Layout on the disk: `Data\<Project>\<Type>\<Year>\<Month>\<Date>\[Device]\file`. File names are the real names. The file's modified date is the capture date (set since v1.9.0, also on rebuilt disks).
- Older versions are plain files in `.versions\<name>\v0001_<time>.ext` beside the current file.
- `READ ME FIRST (Windows).txt` and `FILE-LIST.csv` (name, size, date, checksum, project, tags, description; opens in Excel) are in the disk root. They are rewritten daily, after every rebuild and when a set is created, and by the check below.
- Names are made safe for NTFS when the file is stored (no `<>:"/\|?*`, no trailing dot or space, no CON/PRN/..., a path limit that keeps the file and a later `.versions` copy under 259 characters).

## Self-check
- Dashboard: Storage sets, "Standalone readability" card. Result per disk: files present of expected, verdict, reasons. "Deep check" also re-reads every file and compares its checksum.
- Command line: `hexarch standalone-check [deep]` (exit code 2 when a disk fails).
- API: `GET /standalone`, `POST /standalone/check {disk?, deep?}`.
- A daily run raises a warning alert for a disk that would not give everything back.
- The check compares the disk with the catalog: missing or still pending files, wrong sizes (and checksums when deep), names Windows cannot use, case-only duplicates, filesystem type, encrypted files.

## Every case where one disk does NOT hold everything
| Case | What happens | Status |
|---|---|---|
| Disk was away or failed when a file arrived (degraded write) | The file is "pending" for that disk until it returns or is replaced, then it is copied. Until then this disk lacks that file. The check lists it as missing/pending. | Reported by the check. Fixed by resync. Tested |
| Third copy of a 1:2 file still in flight | Same as above, short window. | Reported. Tested |
| Rebuilt or spare disk | The new disk gets every file at the same path, with the capture date, and then a README and file list. | Tested (3-copy set, spare takeover) |
| Several sets | A disk holds all files of ITS set only. Files are spread over sets by placement (balance, project, or a policy). Pulling one disk gives that set, not every set. To have everything in one pull, use one set. | By design, documented |
| Set full, file went to the next set (v1.5.0) | The file is whole on the other set, not on this set's disks. | By design |
| File larger than one set | Refused, never split. | By design |
| Encryption on | The file is there with its real name, but its content is encrypted. It opens only with `hexarch-decrypt` (copy in `_ARCHIVE\tools`) and the password. Off by default. | Documented, tested on Linux |
| Deleted files waiting in trash | They live in `_ARCHIVE\trash`, not in `Data`. Until purged they can be restored. | By design |
| Tags, descriptions, tag-based search | Stored in the catalog and in `_ARCHIVE\manifest`. They are NOT in the folder tree, only in `FILE-LIST.csv` (as of the last refresh). | Documented |
| Name changed to be NTFS-safe, or shortened | Real original name is in `FILE-LIST.csv` (column "original name"). The folder name may differ from what was uploaded. | Documented |
| Duplicates | Stored as separate files, so nothing is only a pointer. | Tested |
| Disk formatted ext4 or other non-NTFS | Windows cannot read it. The check fails the disk. Policy default is NTFS only. | Reported by the check |
| BitLocker on the disk | Windows asks for the BitLocker password or recovery key first. Keep the recovery key. | Documented |
| Proxy previews, thumbnails | Not on the disks (rebuilt on demand). They are not archive data. | By design |

## Tested vs untested
- Tested (automated, Linux): every disk of a 1:2 set and a 1:1 set holds an identical tree (names, sizes, dates) after uploads with several versions, deletes, awkward and very long names; spare takeover and rebuild give the same result; a disk that missed a file is reported; the check fails on missing, damaged and badly named files.
- Not tested: a real Windows PC opening the disk, a real NTFS volume written by Windows or ntfs-3g, long-path behaviour on Windows, Excel opening FILE-LIST.csv, real hardware. There is no Windows machine in the build environment.

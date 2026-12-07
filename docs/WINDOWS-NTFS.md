# NTFS disks and Windows access

The RFP asks that archive drives can be recovered with an ordinary desktop PC and no special software. HexArch meets this with two rules:

1. **Every archive disk is a plain NTFS volume.** HexArch policy `filesystem_policy = ntfs` (default) refuses to initialize any other filesystem.
2. **Everything on the disk is a normal folder and file.** No container, no proprietary format. Layout:

```
E:\                      (or any mount folder)
  Data\<Project>\<Type>\<Year>\<Month>\<Day>\<Device>\file.ext   your files, original bytes
  _ARCHIVE\README_RECOVERY.txt     plain-language recovery steps
  _ARCHIVE\disk.json               disk identity (JSON, readable in Notepad)
  _ARCHIVE\manifest\...            per-file records (JSON)
  _ARCHIVE\catalog-backup\...      catalog snapshots
  _ARCHIVE\tools\                  stand-alone decrypt tool for encrypted files
```

Unencrypted files open directly in Windows Explorer. Files stored with encryption need the bundled decrypt tool and the key (see SECURITY.md).

## What HexArch checks
| Check | Where | Behaviour |
|---|---|---|
| Filesystem type under each disk | Linux: `/proc/self/mountinfo` (ntfs, ntfs3, ntfs-3g, fuseblk). Windows: `GetVolumeInformation` | shown in `GET /disks` and the scan list as `filesystem` |
| Initialize policy | `POST /disks/init` | refused unless NTFS (`filesystem_policy=any` overrides) |
| Ongoing check | health loop | warning alert `disk.not_ntfs` for any online disk that is not NTFS |
| File names | `SafeName` | replaces `< > : " / \ | ? *` and control characters, strips trailing dots and spaces, prefixes reserved names (CON, PRN, AUX, NUL, COM1-9, LPT1-9), caps a name at 200 characters |
| Path length | store | rejects paths over `max_path_len` (default 240) so Windows tools without long-path support can open them |
| Case | catalog | names that differ only in case are the same file (a new version), as on NTFS |

`fuseblk` is reported as NTFS but marked `verified:false`, because exFAT also reports that name under FUSE.

## Linux host
Format and mount (replace `/dev/sdX1`):
```
sudo mkfs.ntfs -f -L HEXARCH-BAY01 /dev/sdX1          # package: ntfs-3g (mkfs.ntfs) 
sudo mkdir -p /mnt/hexarch/bay01
sudo mount -t ntfs3 -o noatime,windows_names,uid=hexarch,gid=hexarch /dev/sdX1 /mnt/hexarch/bay01
```
`ntfs3` is in Linux 5.15 and newer. `windows_names` makes the kernel reject illegal Windows names. On older kernels use `ntfs-3g` (`mount -t ntfs-3g -o big_writes,noatime,windows_names ...`); it is slower. Put the mounts in `/etc/fstab` by UUID with `nofail`. `disk_globs` in `hexarch.json` should match `/mnt/hexarch/bay*`.

Always shut HexArch down (or take the set offline) and unmount cleanly before moving a disk. An NTFS volume that was not unmounted cleanly is marked dirty and Windows will run chkdsk on it.

## Windows host
Run HexArch as a service (`hexarch service install`). Present each disk as its own volume and format it NTFS:
```
Get-Disk                                            # find the disk number
Initialize-Disk -Number 3 -PartitionStyle GPT
New-Partition -DiskNumber 3 -UseMaximumSize | Format-Volume -FileSystem NTFS -NewFileSystemLabel HEXARCH-BAY01 -AllocationUnitSize 65536
New-Item -ItemType Directory C:\hexarch\bays\bay01
Add-PartitionAccessPath -DiskNumber 3 -PartitionNumber 2 -AccessPath C:\hexarch\bays\bay01
```
Set `disk_globs` to `C:\\hexarch\\bays\\bay*` (or drive letters `E:\\`). Disks mounted as folders are used because 84 bays exceed the 26 drive letters.

## Recover on any Windows PC
Plug the disk in, open it in Explorer, open `_ARCHIVE\README_RECOVERY.txt`, copy `Data\`. Nothing to install.

## Volume size and cluster size
NTFS holds at most 2^32 clusters per volume. With the default 4K cluster that is 16 TB, so a 24 TB drive cannot be fully used. Format large drives with a bigger cluster: 8K gives 32 TB, 64K gives 256 TB. Use 64K for the archive disks. A single file up to the volume size is allowed, so 1 TB files are fine. See LARGE-FILES.md.

## Tested and untested
| Item | Status |
|---|---|
| Filesystem type parsing (ntfs, ntfs3, fuseblk, nested mounts, escaped paths) | TESTED (unit test, Linux) |
| Policy refuses non-NTFS, `any` allows | TESTED (Linux, ext4/overlay temp dirs) |
| Windows file name rules, reserved names, path length, case collisions | TESTED (unit tests) |
| Windows build compiles (`GOOS=windows`) | TESTED (cross-compile) |
| Mounting and writing a real NTFS volume (ntfs3 or ntfs-3g) | UNTESTED (the build sandbox has no NTFS driver or block devices) |
| Reading a HexArch disk on a real Windows PC | UNTESTED (no Windows machine available) |
| Windows `GetVolumeInformation` filesystem check, Windows service | UNTESTED (compiles only) |

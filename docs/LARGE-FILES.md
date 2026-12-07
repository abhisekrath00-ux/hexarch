# Large files (no size cap)

HexArch has no file size limit. A 1 TB file can be uploaded, mirrored on 2 or 3 disks, verified, rebuilt, backed up and downloaded. The only limits are physical: free space and the NTFS volume size.

## Rules to know
- A file is stored whole on one set (no striping). Every disk of that set needs enough free space for the file. A 1 TB file needs a set whose disks each have more than 1 TB free.
- The size field in the catalog is 64-bit (BIGINT on PostgreSQL).
- Memory use does not grow with file size: files are streamed through a 1 MB buffer while the SHA-256 is computed.
- The HTTP server has no body or write timeout, so a long upload or download does not time out. Only the header read and idle connections have timeouts.
- `max_upload_gb` is 0 (unlimited). Set a number only if you want a policy limit.

## Ways to upload, and what happens after a break
| Way | Staging | After a broken connection |
|---|---|---|
| Web UI, files over 256 MB | 32 MB chunks staged on the archive disk | Retries and resumes by itself. Survives a server restart |
| API resumable (`POST /uploads`, `PUT` chunks with `X-Offset`, `POST complete`) | Staged | `GET /uploads/{id}` returns bytes received, continue from there. Survives a restart |
| API single request `POST /files` | None, streamed into the archive | Nothing is stored. Send again |
| FTPS | None, streamed into the archive | Nothing is stored. Send again (FTPS and SFTP do not resume) |
| SFTP | Spooled in the staging folder, then archived | Nothing is stored. Send again |
| Hot folder | Read from the folder | Retried on the next poll |

Staging space: a resumable upload needs the file size free on the staging disk (plus 1 GB reserve), then the final copies need the file size on each disk of the set. HexArch checks both before accepting the upload and answers `507 not enough space`. Streamed uploads (single request, FTPS) need no staging.
Staging folder: setting `staging_dir`, otherwise `_ARCHIVE/staging` on the online disk with most free space, otherwise `<data>/staging`. Abandoned uploads are deleted after `upload_expire_hours` (default 72).

## When a set is full: moving to the next set
HexArch places each file on one set (the set of the right protection profile with room, per the placement mode). If that set cannot take the file:
1. Before writing: sets without room are skipped and the next healthy set of the same profile is used. The user sees a notice such as "Not enough space in P01 (Survey A) (30 MB free) for this 100 MB file, so it is stored on set P02 (Survey B) instead." It is also an INFO alert and an audit entry (`upload.set_full`).
2. During the write: if a set runs out of space part way, the partial copies are removed and the file restarts on the next set. This works when the source can be re-read: web chunked uploads (staged), SFTP (spooled) and the API resumable flow. A pure live stream (single-request upload, FTPS) cannot be re-read: it fails with "not enough space ... send again", and the resend goes to a set with room. FTPS clients that send ALLO get the right set up front.
3. If no set can fit it: refused with 507, an alert and an audit entry (`upload.refused`). Nothing is written.
Only sets of the same profile are used, so a P2 (3 copy) project never lands on a P1 (2 copy) set because of space. A full disk is never marked failed.

### A file larger than any single set
A file is stored whole on one set and is not split across sets. If it is larger than the free space of every set (the smallest disk of the set decides), it is refused with the message above. Options: add a set built from larger disks, free space, or split the file before upload (for example `split -b 500G` and join after download). Splitting one file across sets automatically is not built.

## Disk full
- Before writing: refused with 507 and a clear message.
- During writing: the partial copies are removed, the catalog is not changed, a staged upload keeps its bytes so you can free space and call complete again.

## Preview and thumbnails
Video and audio previews are built only for files up to `proxy_max_gb` (default 20). Above that the viewer streams the original with Range (seek works). Preview work files are made on the staging disk. Images above 64 MB or 100 megapixels get no thumbnail. Text extraction for search reads at most 64 MB per file.

## Download
Range requests are supported, so players seek and downloads resume.

## NTFS limits
A file of 1 TB is far below the NTFS limit (about 256 TB). The volume limit is 2^32 clusters: 4K clusters give 16 TB, 8K 32 TB, 64K 256 TB. 24 TB drives must be formatted with a cluster size of 8K or more. Use 64K for the archive. See WINDOWS-NTFS.md.

## Tested and untested
Tested in the sandbox (automated): a 5 GB streamed file stored with 2 copies, size and SHA-256 checked, range read above 4 GiB (`HEXARCH_BIG_TEST=5 go test -run BigFileStreamed ./internal/core`); a declared 1 TB upload refused with 507 and nothing written; 1 TB size round trip in the catalog on SQLite and PostgreSQL; resumable upload across a server restart; chunk past declared size refused; preview skipped above the limit.
Not tested: a real 1 TB file on real disks (the sandbox has about 16 GB free), SFTP and FTPS of very large files with real clients, browser chunked upload of a multi-GB file, network drop during a real upload, real disk-full on NTFS, 24 TB NTFS volumes. Run `hexarch bench` and a 100 GB trial upload on the real hardware before go-live.

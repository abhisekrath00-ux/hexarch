# Deletion control (1.3.0)

Nothing is deleted in one click. The old `DELETE /api/v1/files/{id}` returns 409.

## The three steps
1. **Request.** Any user with write access to the file's project gives a reason (at least 10 characters). `POST /files/{id}/delete-request {"reason": "..."}`.
2. **Approve.** A user holding `files.delete` (the built-in `admin` role, or a custom role you give that permission) adds a note and re-enters their password. `POST /delete-requests/{id}/approve {"password","note"}`.
3. **Confirm.** A `files.delete` holder re-enters their password and types the phrase `DELETE <file name>` exactly. `POST /delete-requests/{id}/execute {"password","confirm"}`. The file moves to the recycle bin on every copy.

Rules:
- With two or more active users who hold `files.delete`, the requester cannot approve their own request. With one, that person may (the three steps still apply).
- An approval lapses after `delete_approval_hours` (default 24) and an unapproved request after 7 days.
- The requester can cancel, a super admin can reject: `POST /delete-requests/{id}/close {"note"}`.
- Wrong passwords count toward the normal account lockout and are logged as `delete.reauth`.
- **Recycle bin:** a file can be restored (`POST /files/{id}/restore`) until the bin is emptied.
- **Emptying the bin** needs `files.delete`, the password and the phrase `PURGE <n> FILES`: `POST /trash/purge {"password","confirm"}`. Automatic purge after `trash_days` is off (`trash_auto_purge=false`).

## Audit trail
Actions logged in the tamper-evident audit log: `delete.request`, `delete.approve`, `delete.execute`, `delete.reject`, `delete.cancel`, `delete.reauth` (failed password), `trash.purge`, plus the earlier `file.delete`. Refusals are logged with result `refused`. The webhook event `delete.requested` is sent on step 1.

## Tested
`internal/api/delete_test.go` (SQLite and PostgreSQL): all three steps, wrong password, wrong phrase, short reason, normal user blocked, two-person rule, reject, purge gate, audit entries, audit chain verifies. UI flow checked in headless Chrome.

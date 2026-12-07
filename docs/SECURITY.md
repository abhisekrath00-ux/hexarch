# Security notes

- Web and API: TLS 1.3 only, private CA created on first run. Plain HTTP is not served by `serve`.
- Passwords: argon2id, minimum length setting, lockout after repeated failures. Sessions use HttpOnly SameSite cookies and require the `X-HexArch` header on changes. API tokens are shown once and stored hashed.
- Roles: admin, standard (per-project grants), auditor (read only). Enforced in the API for every route; the route table declares the role.
- Ingest: SFTP and FTPS (explicit TLS, data channel always encrypted) users can only upload to their project; no read-back, delete or rename. Plain FTP is not offered.
- Disks: files are plain unless the policy encrypts them. Encrypted files use AES-256-GCM per chunk; the key ring needs the passphrase or k shares. Losing them means losing the data.
- Audit: append-only hash chain; verify with `hexarch verify-audit`.
- HA: epoch fencing stops two servers writing the same disks. Fencing a dead server is manual unless `ha_fence_command` is set.
- Not covered: protection against someone with root on the server, physical theft of unencrypted disks, ransomware that has the admin password. Keep an offline copy.

## Encryption default
**Decision (user, Dec 2026): per-file encryption is OFF by default and can be switched on when required.** With it off, every disk opens on any Windows PC with no special software (RFP 1.C.6). Turn it on per policy (Policies page, Encrypt) or for everything (setting `encryption_mode`), or use BitLocker, when a site needs encryption at rest (RFP 6.7.1). Transfers are always encrypted (TLS, SFTP, FTPS).

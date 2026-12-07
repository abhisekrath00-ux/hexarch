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

## Encryption options (v1.8.0)

Encryption at rest is **off by default** and is turned on from the Encryption page (all new files, or per project with a policy). When it is on you choose the algorithm suite for new files. Files already stored keep their suite and stay readable.

| Suite | Data encryption | File key wrapping | Notes |
|---|---|---|---|
| aes256gcm (default) | AES-256-GCM, 1 MiB chunks | AES-256-GCM under the data key | Format v1 |
| xchacha20 | XChaCha20-Poly1305 | AES-256-GCM under the data key | For CPUs without AES hardware |
| hybrid-pqc | AES-256-GCM | X25519 + ML-KEM-768 (FIPS 203), HKDF-SHA256 | Post-quantum key wrapping |
| hybrid-pqc-xc | XChaCha20-Poly1305 | X25519 + ML-KEM-768, HKDF-SHA256 | Post-quantum key wrapping |

What "post-quantum" means here, honestly:
- The data itself is encrypted with a 256-bit symmetric key. A quantum computer (Grover) leaves about 128 bits of security, which is still safe. Symmetric encryption was never the weak part.
- The weak part is how the file key is shared. The hybrid suites wrap every file key with both X25519 and ML-KEM-768 and mix the two secrets with HKDF. An attacker must break both.
- ML-KEM comes from the Go standard library (crypto/mlkem, BSD licence, part of Go's FIPS 140-3 module code). X25519, HKDF, AES-GCM and XChaCha20-Poly1305 are from the Go standard library and golang.org/x/crypto. No new dependency was added. This is not a certified (CMVP) build.
- Hybrid suites need only the public keys to encrypt, so uploads keep working while the key ring is locked. Reading needs the key ring unlocked.
- The key ring password (scrypt) and Shamir shares are classical and symmetric. They are not a post-quantum weakness, but their strength is the password you choose.
- **ML-DSA (post-quantum signatures) is not built.** Go 1.26 has no ML-DSA in the standard library, and the only free implementation we could use is a third-party library without a validated build. The AEAD tag already detects any change to a file, so a signature would only add proof of origin. It is on the list for when the Go standard library ships it.

NTFS and BitLocker:
- Encrypted files are ordinary files on NTFS (header "HXAE"), so any PC can copy the disk but only the free decrypt tool plus the password can read the contents. The tool is `hexarch decrypt -in FILE_OR_FOLDER -out OUTPUT` and is copied to every disk in _ARCHIVE/tools. It needs no server and no database.
- EFS and BitLocker are not post-quantum: BitLocker uses AES-XTS for the disk, and its recovery password is not a post-quantum key exchange. Windows has no post-quantum file system encryption. Real post-quantum protection on NTFS therefore means encrypting above the file system, which is what the hybrid suites do.
- BitLocker can be managed from the dashboard on a Windows host (manage-bde): status per disk, turn on, lock, unlock, store the recovery key sealed. Safety rules: every turn-on and lock needs a typed confirmation (ENABLE or LOCK plus the disk id); locking a disk of a live set needs an explicit acknowledgement and a stored recovery key; turning on needs the key ring unlocked, so the recovery password is stored first. On Linux HexArch cannot turn BitLocker on or off; an existing BitLocker volume can be unlocked outside HexArch with cryptsetup (--type bitlk) or dislocker. The Windows path was tested only against a simulated manage-bde.

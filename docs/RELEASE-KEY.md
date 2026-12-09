# Release signing key

Every release carries `SHA256SUMS` and `SHA256SUMS.sig` (ed25519). Anyone can check them with the public key in `keys/release.pub` and `hexsign verify`.

## Who holds the key
Until the owner installs their own key, releases are signed with a **development key** kept in the build sandbox (public key in `keys/release.pub`). That key is not for production trust. The production key is generated **on the owner's own device, during install**, so nobody else ever sees the private key or its passphrase.

## On-device key generation (default since v1.22.0)
The key is created on the server itself, in real time, while HexArch is being installed. The owner only chooses the passphrase. Nothing is sent anywhere first.

- Windows install (`install.ps1`, including the laptop rig): after the service is installed it asks for the passphrase (hidden, typed twice) and writes `C:\ProgramData\HexArch\release.key` (encrypted) and `release.pub`. Unattended installs set `HEXSIGN_PASSPHRASE` first, or skip with `-NoKeygen`.
- Linux HA install (`install-server1.sh`): after the stack is up it runs `hexarch release-keygen` inside the container, asking for the passphrase the same way. The key lives in the HexArch state volume (`/var/lib/hexarch/release.key`).
- Any time later, on the device: `hexarch release-keygen -out release.key -pub release.pub` (CLI), or `POST /api/v1/system/release-key` with `{"passphrase":"..."}` (admin), or the optional `release_passphrase` field of first-run `POST /api/v1/setup`. `GET /api/v1/system/release-key` shows the public key and fingerprint.

The passphrase must be 12 or more characters. The private key file is encrypted with PBKDF2-SHA256 (600,000 rounds) and AES-256-GCM. Generation refuses to overwrite an existing key and prints the public key fingerprint.

Then:
1. Back up `release.key` to two offline places (USB stick, safe). Store the passphrase separately, for example in a password manager. If either is lost the key cannot be recovered and a new key must be made.
2. The public key travels WITH the first thing it signs (a release `SHA256SUMS.sig`, a signed test report), never ahead of it by chat. The fingerprint is confirmed against `GET /api/v1/system/release-key` on the device itself.
3. The maintainer replaces `keys/release.pub` with it. From that release on, the verification key is yours, and the changelog says so.

## Sign a release (owner)
Download `SHA256SUMS` from the release page, then:
```powershell
.\hexsign.exe sign -key C:\ProgramData\HexArch\release.key SHA256SUMS
```
Enter the passphrase. Upload the new `SHA256SUMS.sig` to the release (replacing the development signature). Check: `.\hexsign.exe verify -pub keys\release.pub SHA256SUMS`.

## Lost or leaked key
Make a new key, publish its public key in a new release signed with the old key if you still have it (otherwise announce the new fingerprint through a channel your users already trust), and list the old fingerprint as revoked in CHANGELOG.md.

## Tested
Generate, sign, verify, wrong passphrase refused, tampered file refused, overwrite refused: run on Linux. Not tested: typing the passphrase in a Windows console (hidden input uses the standard terminal library).

# Release signing key

Every release carries `SHA256SUMS` and `SHA256SUMS.sig` (ed25519). Anyone can check them with the public key in `keys/release.pub` and `hexsign verify`.

## Who holds the key
Until the owner installs their own key, releases are signed with a **development key** kept in the build sandbox (public key in `keys/release.pub`). That key is not for production trust. The owner generates the production key on their own machine, so nobody else ever sees the private key or its passphrase.

## Create the production key (owner, once)
`hexsign.exe` is in the Windows zip (`hexsign` for Linux can be built with `go build ./cmd/hexsign`).
```powershell
.\hexsign.exe keygen -out $env:USERPROFILE\hexarch-release.key -pub $env:USERPROFILE\release.pub
```
It asks for a passphrase (12 or more characters, typed hidden, asked twice). The private key file is encrypted with PBKDF2-SHA256 (600,000 rounds) and AES-256-GCM. It refuses to overwrite an existing key. The command prints the public key fingerprint.

Then:
1. Back up `hexarch-release.key` to two offline places (USB stick, safe). Store the passphrase separately, for example in a password manager. If either is lost the key cannot be recovered and a new key must be made.
2. Send back only `release.pub` (the public key, one line of hex) and the fingerprint. Never send the `.key` file or the passphrase.
3. The maintainer replaces `keys/release.pub` with it. From that release on, the verification key is yours, and the changelog says so.

## Sign a release (owner)
Download `SHA256SUMS` from the release page, then:
```powershell
.\hexsign.exe sign -key $env:USERPROFILE\hexarch-release.key SHA256SUMS
```
Enter the passphrase. Upload the new `SHA256SUMS.sig` to the release (replacing the development signature). Check: `.\hexsign.exe verify -pub keys\release.pub SHA256SUMS`.

## Lost or leaked key
Make a new key, publish its public key in a new release signed with the old key if you still have it (otherwise announce the new fingerprint through a channel your users already trust), and list the old fingerprint as revoked in CHANGELOG.md.

## Tested
Generate, sign, verify, wrong passphrase refused, tampered file refused, overwrite refused: run on Linux. Not tested: typing the passphrase in a Windows console (hidden input uses the standard terminal library).

# Support lifecycle

## Versioning
Semantic versioning: MAJOR.MINOR.PATCH.
- PATCH: bug and security fixes, no catalog or on-disk format change.
- MINOR: new features. Catalog migrations are forward-only and run automatically. The disk format stays readable by older minors of the same MAJOR.
- MAJOR: may change formats. A migration guide ships with it.

## Support windows
| Release type | Support |
|---|---|
| Latest MINOR | Full: features, bug fixes, security fixes |
| Previous MINOR | Security and critical bug fixes for 12 months after the next MINOR ships |
| Older | End of life. Upgrade to a supported MINOR. |
Dates below are commitments of the project owner and are placeholders until the owner confirms them.

## Patch policy
- Critical security fix (remote exploit, data loss): patch release as soon as a fix is verified, target 7 days.
- High: next patch, target 30 days.
- Other: next MINOR.
- The Go toolchain is bumped to the newest patch release when `govulncheck` reports a finding in the shipped binary.

## Data format guarantee
Files on disk keep the documented layout (`docs/FORMATS.md`, `docs/STANDALONE-READABILITY.md`). A format change needs a MAJOR version and a documented, offline migration.

## Upgrades
Offline upgrade packages are signed (see `docs/RELEASE.md`). Upgrade one MINOR at a time unless the changelog says otherwise. Keep a catalog backup before upgrading (`hexarch` backup tools, `docs/DR.md`).

## End of life
EOL versions get no fixes. The announcement is in the CHANGELOG at least 6 months ahead.

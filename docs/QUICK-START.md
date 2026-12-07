# Quick start

About 15 minutes from a fresh server to a first stored file.

## 1. Install
On a Linux server with the release package unpacked:

    sudo ./deploy.sh --yes --interface eth0 --ip 192.168.10.20/24 --gateway 192.168.10.1

`deploy.sh` checks the package signature, runs the preflight and a self-test, installs Docker if it is missing (offline from `docker-offline/` or from the distribution), and starts HexArch. It stops at the first failed check and says which one. See `docs/INSTALL.md` for the manual route and Windows.

## 2. Create the administrator
Open `https://<server address>:8443`. The first page asks for an organisation name, a user name and a password. There is no default account and no default password. The password needs 12 or more characters, upper and lower case, a digit and a symbol; a bar shows how strong it is.

A short tour opens after you sign in. You can run it again from Getting started or Guides.

## 3. Follow Getting started
The Getting started page lists each step with its live state:

| Step | Required | Where |
|---|---|---|
| Administrator account | yes | done at first run |
| Fixed IP address | yes | Network and time |
| Time source | yes | Network and time |
| Catalog database | yes | PostgreSQL is the standard. A SQLite install is shown as "Recommendation: move to PostgreSQL" (`hexarch migrate-db`) |
| Disks | yes | Storage sets, scan and add |
| First storage set | yes | Storage sets: 2 disks for 1:1, 3 for 1:2 |
| First file | yes | Files, upload |
| Encryption | optional | Encryption |
| Alert delivery | optional | Settings |

## 4. Add people
Users page: create accounts with the role Administrator, Standard or Auditor. A new user must change the password at first sign-in.

## Help inside the program
- The Help button (top right of every page) explains the page.
- Guides has short guides per role and the feature tour.
- `/api/docs` is the API reference.

## If something fails
Run `hexarch selftest` on the server, or `hexarch diagnose` to write a support bundle without passwords or file contents.

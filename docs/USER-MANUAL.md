# HexArch user manual

## Sign in
Open the address your administrator gave you (`https://...:8443`). Sign in with your name and password. If you are asked to change the password, do it first. After repeated wrong passwords the account is locked for a while: ask the administrator to unlock it.

## Upload
Files page, Upload. Choose the project, add tags and a description, then drop files or whole folders. Large uploads can resume if the connection drops. The system keeps the original file name, records who uploaded and when, and stores several copies on separate disks. Folders are organised by date and device automatically.
Scanners and devices can send files by SFTP or FTPS if the administrator has set up an ingest endpoint.

## Find files
Search page. Type words from the name, tags, description or (for documents) the text inside. Typing mistakes are tolerated. Filter by project, type, device, date or size; the counts beside the filters show what is available. When the search engine highlights a match, the matching words appear in the result.

## Open and download
Click a file to see its details, versions and where its copies are. Download sends the whole file, or only the part you ask for if your tool requests a byte range. Select several files and use Download as ZIP.

## Versions, duplicates and trash
Uploading a file with the same name makes a new version; older versions stay and can be restored. Duplicates (same content) are flagged. Deleted files go to Trash and can be restored until the administrator's retention period ends.

## Your account
Change your password on your profile. Ask the administrator for an API key if you want a script to use the archive (see INTEGRATIONS.md and the Python SDK).

## What you cannot do
You only see projects you own or were given. Administration pages are for administrators and auditors.

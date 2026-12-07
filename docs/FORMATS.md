# File formats (1.3.0)

**Rule: HexArch never refuses a file because of its type.** Bytes are stored, hashed, copied and returned unchanged. Classification, preview and text search are extras on top.

## How a file is classified
1. By extension from the class table (380+ extensions; editable with the `doctype_map` setting). The first class that claims an extension wins, so results are stable.
2. If the extension is unknown or missing, by the first bytes (PDF, ZIP, gzip, 7z, RAR, PNG, JPEG, GIF, TIFF, BMP, WAV/AVI/WEBP, MP4/MOV, MKV, OGG, FLAC, MP3, DICOM, SQLite, EXE/ELF, OLE, RTF, Parquet, HDF5, FITS, glTF, STL, PEM, fonts and more), then plain text detection.
3. Anything else is class `Other`.

Classes: Video, Image, Audio, Document, Spreadsheet, Presentation, Email, Medical, CAD, 3D, GIS, Graphic, Code, Compressed, Executable, Database, Scientific, Disk image, Font, Certificate, Log, Other. The full list with the support level of every extension is at `GET /api/v1/formats` and in Integrations, "Supported formats".

## What each level gives
| Level | Applies to | What you get |
|---|---|---|
| Store only | everything | Stored with copies, SHA-256, size, MIME, tags, versions, search by name and tags, download with Range |
| Thumbnail | JPEG, PNG, GIF | Small image in lists and the viewer |
| In-browser image | PNG, JPEG, GIF, WEBP, BMP, SVG, AVIF (if the browser supports it) | Full image in the viewer |
| Video/audio preview | any video or audio ffmpeg can read | 480p H.264 MP4 and poster, or AAC M4A and waveform, played in the viewer with seeking |
| Text search | plain text, code, CSV/TSV, JSON, XML, HTML, logs, Office (docx xlsx pptx), OpenDocument, PDF | Content is indexed (built-in engine, OpenSearch when enabled). PDF needs pdftotext |
| PDF/text view | PDF, text-like files | Shown in the viewer (text shows the first 256 KB) |

RAW camera files, HEIC, TIFF, DICOM, CAD (DWG, STEP), 3D (STL, GLB), GIS (SHP) and the rest are **store only** with correct classification and MIME; the viewer says so and offers Download. Encrypted files get no preview and no text index.

## Tested
`TestUniversalFormats` stores 26 odd cases (no extension, unknown extension, zero bytes, huge name, reserved Windows name, Unicode name, disguised ELF/SQLite/DICOM/PDF, 3 MB random) and checks bytes, hash, size and class after read-back. `TestVideoAudioProxies` runs the real ffmpeg: MP4 to 480p H.264, WAV to M4A, a corrupt "video" fails cleanly and leaves no partial file. Not tested: real camera RAW, DICOM and CAD files from real devices; very large (100 GB+) video proxies; browsers other than headless Chrome.

## Preview settings
`proxy_video`, `proxy_audio` (true), `proxy_height` (480), `ffmpeg_path` (empty = PATH). API: `GET /files/{id}/proxy`, `/poster`, `/proxy-info`; `POST /files/{id}/proxy`; `GET /proxies/status`; `POST /proxies/backfill`.

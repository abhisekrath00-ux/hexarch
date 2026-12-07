package core

import (
	"bytes"
	"mime"
	"net/http"
	"sort"
	"strings"
)

// Universal format support. HexArch stores any bytes under any name. A type that
// is not known is filed as "Other" and kept like every other file. The tables
// here only decide the class shown in the catalog, the preview, and how much
// text can be searched. They never cause a file to be refused.

func init() {
	// An extension keeps the first class that claims it (base table, then this order),
	// so the result never depends on map iteration order.
	taken := map[string]bool{}
	for _, exts := range defaultTypeMap {
		for _, e := range exts {
			taken[e] = true
		}
	}
	order := []string{"Video", "Image", "Audio", "Document", "Spreadsheet", "Presentation", "Email", "Medical", "CAD", "3D", "GIS", "Graphic", "Code", "Compressed", "Executable", "Database", "Scientific", "Disk image", "Font", "Certificate", "Log"}
	for _, t := range order {
		for _, e := range strings.Fields(moreTypes[t]) {
			if !taken[e] {
				taken[e] = true
				defaultTypeMap[t] = append(defaultTypeMap[t], e)
			}
		}
	}
	for ext, m := range extraMimes {
		mime.AddExtensionType("."+ext, m)
	}
	for _, e := range strings.Fields(moreText) {
		textExts[e] = true
	}
}

var moreTypes = map[string]string{
	"Video":        "webm flv ogv 3gp 3g2 mts m2ts vob asf divx rm rmvb braw r3d ari arx nev mxf dnxhd prores",
	"Image":        "jp2 j2k jxl avif heif ico tga pcx pbm pgm ppm pnm exr hdr dpx cin raf orf rw2 pef srw x3f raw rwl 3fr erf kdc mrw nrw sr2 srf crw arw fits fit nii dicom ima",
	"Audio":        "opus aiff aif aifc wv ape amr mid midi mka ac3 dts caf au",
	"Document":     "doc docm dotx dot odp rtf pages epub mobi azw3 djvu xps tex pub vsd vsdx one wpd wps odf msg eml mbox pst ost emlx",
	"Spreadsheet":  "xlsm xlsb xlt tsv numbers odc",
	"Presentation": "ppt pptx pptm pps ppsx key odp",
	"Graphic":      "sketch fig xd indd cdr emf wmf pdn xcf kra blend",
	"Code":         "rb php pl lua rs swift kt kts scala r jl dart vb vbs asm s hpp cc cxx html htm css scss less ini toml cfg conf properties gradle make cmake tf proto graphql ipynb rmd",
	"Compressed":   "zst lz4 lzma cab arj ace z lz jar war ear apk ipa deb rpm dmg pkg whl nupkg tbz2 txz cpio",
	"Executable":   "so dylib o a lib sys ocx com scr elf out app appimage wasm class pyc",
	"Database":     "db sqlite sqlite3 mdb accdb mdf ldf bak dbf frm ibd myd parquet avro orc rdb ndjson dump sql.gz",
	"CAD":          "dwg dxf dwf rvt rfa ifc step stp iges igs sldprt sldasm prt catpart catproduct ipt iam 3dm skp dgn",
	"3D":           "stl obj fbx dae gltf glb 3ds ply x3d usd usdz abc max ma mb",
	"GIS":          "shp shx dbf prj kml kmz gpx geojson gml gpkg tif.aux las laz e57 mif tab asc",
	"Medical":      "dcm dicom nii nrrd mha hl7",
	"Font":         "ttf otf woff woff2 eot",
	"Disk image":   "iso img vhd vhdx vmdk qcow2 vdi wim",
	"Email":        "eml msg mbox pst ost emlx",
	"Scientific":   "hdf5 h5 nc mat npy npz fits sav sas7bdat dta rds rdata",
	"Log":          "log out trace evtx etl pcap pcapng cap",
	"Certificate":  "pem crt cer key p12 pfx csr der gpg asc",
}

const moreText = "html htm css scss ini toml cfg conf properties tsv rb php pl lua rs swift kt scala r jl dart ps1 bat tex ipynb proto graphql tf gradle rmd rst asc srt vtt ass kml gpx geojson svg eml ndjson"

var extraMimes = map[string]string{
	"mkv": "video/x-matroska", "webm": "video/webm", "flac": "audio/flac", "opus": "audio/opus", "heic": "image/heic", "avif": "image/avif",
	"dcm": "application/dicom", "gpx": "application/gpx+xml", "kml": "application/vnd.google-earth.kml+xml", "geojson": "application/geo+json",
	"stl": "model/stl", "glb": "model/gltf-binary", "gltf": "model/gltf+json", "7z": "application/x-7z-compressed", "rar": "application/vnd.rar",
	"parquet": "application/vnd.apache.parquet", "sqlite": "application/vnd.sqlite3", "epub": "application/epub+zip", "ipynb": "application/x-ipynb+json",
}

type magic struct {
	off  int
	sig  string
	doc  string
	mime string
}

var magics = []magic{
	{0, "%PDF-", "Document", "application/pdf"},
	{0, "PK\x03\x04", "Compressed", "application/zip"},
	{0, "\x1f\x8b", "Compressed", "application/gzip"},
	{0, "7z\xbc\xaf\x27\x1c", "Compressed", "application/x-7z-compressed"},
	{0, "Rar!\x1a\x07", "Compressed", "application/vnd.rar"},
	{0, "BZh", "Compressed", "application/x-bzip2"},
	{0, "\xfd7zXZ\x00", "Compressed", "application/x-xz"},
	{0, "\x28\xb5\x2f\xfd", "Compressed", "application/zstd"},
	{257, "ustar", "Compressed", "application/x-tar"},
	{0, "\x89PNG\r\n\x1a\n", "Image", "image/png"},
	{0, "\xff\xd8\xff", "Image", "image/jpeg"},
	{0, "GIF8", "Image", "image/gif"},
	{0, "II*\x00", "Image", "image/tiff"},
	{0, "MM\x00*", "Image", "image/tiff"},
	{0, "BM", "Image", "image/bmp"},
	{0, "RIFF", "Video", "application/octet-stream"}, // refined below
	{4, "ftyp", "Video", "video/mp4"},
	{0, "\x1a\x45\xdf\xa3", "Video", "video/x-matroska"},
	{0, "OggS", "Audio", "audio/ogg"},
	{0, "fLaC", "Audio", "audio/flac"},
	{0, "ID3", "Audio", "audio/mpeg"},
	{128, "DICM", "Medical", "application/dicom"},
	{0, "SQLite format 3\x00", "Database", "application/vnd.sqlite3"},
	{0, "MZ", "Executable", "application/vnd.microsoft.portable-executable"},
	{0, "\x7fELF", "Executable", "application/x-elf"},
	{0, "\xca\xfe\xba\xbe", "Executable", "application/java-vm"},
	{0, "\x00asm", "Executable", "application/wasm"},
	{0, "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1", "Document", "application/x-ole-storage"},
	{0, "{\\rtf", "Document", "application/rtf"},
	{0, "PAR1", "Database", "application/vnd.apache.parquet"},
	{0, "\x89HDF\r\n\x1a\n", "Scientific", "application/x-hdf5"},
	{0, "SIMPLE  =", "Scientific", "application/fits"},
	{0, "glTF", "3D", "model/gltf-binary"},
	{0, "solid ", "3D", "model/stl"},
	{0, "AC10", "CAD", "image/vnd.dwg"},
	{0, "-----BEGIN ", "Certificate", "application/x-pem-file"},
	{0, "\xed\xab\xee\xdb", "Executable", "application/x-rpm"},
	{0, "!<arch>", "Executable", "application/x-archive"},
	{0, "ITSF", "Document", "application/vnd.ms-htmlhelp"},
	{0, "wOFF", "Font", "font/woff"},
	{0, "wOF2", "Font", "font/woff2"},
	{0, "\x00\x01\x00\x00\x00", "Font", "font/ttf"},
	{0, "OTTO", "Font", "font/otf"},
}

// SniffType looks at the first bytes of a file. It returns a document type and a
// MIME type, or "Other" and the stdlib guess when the content is not recognised.
func SniffType(head []byte) (doc, mimeType string) {
	for _, m := range magics {
		if len(head) >= m.off+len(m.sig) && string(head[m.off:m.off+len(m.sig)]) == m.sig {
			if m.sig == "RIFF" && len(head) >= 12 {
				switch string(head[8:12]) {
				case "WAVE":
					return "Audio", "audio/wav"
				case "AVI ":
					return "Video", "video/x-msvideo"
				case "WEBP":
					return "Image", "image/webp"
				}
				return "Other", "application/octet-stream"
			}
			return m.doc, m.mime
		}
	}
	if len(head) == 0 {
		return "Other", "application/octet-stream"
	}
	ct := http.DetectContentType(head)
	switch {
	case strings.HasPrefix(ct, "text/"):
		if bytes.IndexByte(head, 0) < 0 {
			return "Document", ct
		}
	case strings.HasPrefix(ct, "image/"):
		return "Image", ct
	case strings.HasPrefix(ct, "video/"):
		return "Video", ct
	case strings.HasPrefix(ct, "audio/"):
		return "Audio", ct
	}
	return "Other", "application/octet-stream"
}

// FormatSupport describes what HexArch does for one extension.
type FormatSupport struct {
	Ext      string `json:"ext"`
	Class    string `json:"class"`
	Preview  string `json:"preview"`  // image, video, audio, none
	Text     bool   `json:"text"`     // content is searchable
	Metadata string `json:"metadata"` // what is read at ingest
}

var officeExt = map[string]bool{"docx": true, "xlsx": true, "pptx": true, "odt": true, "ods": true, "odp": true, "pdf": true}
var imgPreview = map[string]bool{"jpg": true, "jpeg": true, "png": true, "gif": true}

// Support returns the support level for an extension (class from the live map).
func (a *App) Support(ext string) FormatSupport {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	_, class := a.DocType("x." + ext)
	fs := FormatSupport{Ext: ext, Class: class, Preview: "none", Metadata: "name, size, SHA-256, MIME, times, tags"}
	switch class {
	case "Video":
		fs.Preview = "video (ffmpeg proxy and poster)"
	case "Audio":
		fs.Preview = "audio (ffmpeg proxy and waveform)"
	case "Image":
		if imgPreview[ext] {
			fs.Preview = "image (thumbnail)"
		}
	}
	if textExts[ext] || officeExt[ext] {
		fs.Text = true
	}
	return fs
}

// SupportMatrix lists every known extension with its support level.
func (a *App) SupportMatrix() []FormatSupport {
	m := a.DocTypeMap()
	var exts []string
	for e := range m {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	out := make([]FormatSupport, 0, len(exts))
	for _, e := range exts {
		out = append(out, a.Support(e))
	}
	return out
}

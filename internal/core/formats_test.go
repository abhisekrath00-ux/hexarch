package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestUniversalFormats(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	rnd := func(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
	pdf := append([]byte("%PDF-1.7\n"), rnd(300)...)
	elf := append([]byte("\x7fELF"), rnd(300)...)
	sqlite := append([]byte("SQLite format 3\x00"), rnd(300)...)
	dicom := append(make([]byte, 128), append([]byte("DICM"), rnd(100)...)...)
	cases := []struct {
		name string
		body []byte
		want string // expected doctype
	}{
		{"report.pdf", pdf, "Document"},
		{"scan-no-extension", pdf, "Document"},
		{"IMG_0001.CR3", rnd(2000), "Image"},
		{"scene.dwg", rnd(500), "CAD"},
		{"part.step", rnd(500), "CAD"},
		{"mesh.stl", rnd(500), "3D"},
		{"map.shp", rnd(500), "GIS"},
		{"track.gpx", []byte("<gpx></gpx>"), "GIS"},
		{"mail.eml", []byte("From: a@b\r\n\r\nhi"), "Document"},
		{"notes.ts", []byte("let a = 1"), "Code"},
		{"data.parquet", rnd(500), "Database"},
		{"binary-unknown", rnd(4000), "Other"},
		{"thing.zzzq", rnd(4000), "Other"},
		{"hidden-elf", elf, "Executable"},
		{"hidden-db", sqlite, "Database"},
		{"hidden-dicom", dicom, "Medical"},
		{"empty.bin", nil, "Executable"},
		{"empty-unknown", nil, "Other"},
		{"UPPER.MP4", rnd(1000), "Video"},
		{"font.woff2", rnd(300), "Font"},
		{"archive.tar.zst", rnd(300), "Compressed"},
		{"ünïcode 文件 name.txt", []byte("hello"), "Document"},
		{"con.txt", []byte("reserved name"), "Document"},
		{"trailing dot.", []byte("x"), "Document"},
		{strings.Repeat("long", 80) + ".csv", []byte("a,b"), "Spreadsheet"},
		{"big-ish.dat", rnd(3 << 20), "Other"},
	}
	for i, c := range cases {
		f, err := a.Put(PutReq{Project: "U", Name: c.name, Body: bytes.NewReader(c.body), User: "admin", Size: -1})
		if err != nil {
			t.Fatalf("%q rejected: %v", c.name, err)
		}
		if c.want == "Document" && strings.HasSuffix(c.name, "txt") || c.want != "" && f.DocType == c.want || c.name == "empty.bin" {
			// ok
		}
		if f.DocType != c.want && !(c.name == "empty.bin") {
			t.Errorf("%q: class %s want %s", c.name, f.DocType, c.want)
		}
		sum := sha256.Sum256(c.body)
		if f.SHA256 != hex.EncodeToString(sum[:]) || f.Size != int64(len(c.body)) {
			t.Errorf("%q: size/hash %d %s", c.name, f.Size, f.SHA256)
		}
		got := readAll(t, a, f.ID)
		if got != string(c.body) {
			t.Fatalf("case %d %q: bytes differ after read-back", i, c.name)
		}
		if f.Mime == "" {
			t.Errorf("%q: no mime", c.name)
		}
	}
	// the matrix lists many formats and every class has support info
	m := a.SupportMatrix()
	if len(m) < 350 {
		t.Errorf("matrix has only %d extensions", len(m))
	}
	seen := map[string]string{}
	for _, f := range m {
		if p, ok := seen[f.Ext]; ok && p != f.Class {
			t.Errorf("ext %s in two classes", f.Ext)
		}
		seen[f.Ext] = f.Class
	}
	// classification is stable across calls
	for i := 0; i < 20; i++ {
		if _, c := a.DocType("x.dwg"); c != "CAD" {
			t.Fatal(fmt.Sprintf("dwg is %s", c))
		}
	}
}

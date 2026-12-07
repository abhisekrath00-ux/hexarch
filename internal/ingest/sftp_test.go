package ingest

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hexmon/hexarch/internal/core"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type nn struct{}

func (nn) Notify(a core.AlertRec, r bool) {}

func TestSFTPIngest(t *testing.T) {
	root := t.TempDir()
	cfg := &core.Config{NodeID: "n", DataDir: filepath.Join(root, "d"), DiskGlobs: []string{filepath.Join(root, "disks", "b*")}, AllowNonMountpoint: true,
		Ingest: []core.IngestEndpoint{{Name: "cam", Port: 22871, Project: "Cam", Enabled: true, Bind: "127.0.0.1"}}}
	for i := 1; i <= 2; i++ {
		os.MkdirAll(filepath.Join(root, "disks", fmt.Sprintf("b%d", i)), 0o755)
	}
	dbURL, dbDone := core.TestDatabase()
	cfg.DatabaseURL = dbURL
	t.Cleanup(dbDone)
	a, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Notifier = nn{}
	a.Start()
	defer a.Close()
	for _, c := range a.ScanCandidates() {
		a.InitializeDisk(core.InitDiskReq{Path: c.Path}, "admin")
	}
	ds := a.ListDisks(false)
	a.CreateSet("P1", []string{ds[0].DiskID, ds[1].DiskID}, "", "admin")
	if err := a.SetIngestCred("cam", "cam1", "Secret-pass-1", "Cam"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go (&Server{App: a}).Run(ctx)
	time.Sleep(500 * time.Millisecond)

	dial := func(pw string) (*ssh.Client, error) {
		return ssh.Dial("tcp", "127.0.0.1:22871", &ssh.ClientConfig{User: "cam1", Auth: []ssh.AuthMethod{ssh.Password(pw)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
	}
	if _, err := dial("wrong-password"); err == nil {
		t.Fatal("bad password accepted")
	}
	cl, err := dial("Secret-pass-1")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	sc, err := sftp.NewClient(cl)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	f, err := sc.Create("/2026/frame1.jpg")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(f, strings.NewReader(strings.Repeat("jpegdata", 10000)))
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE project='Cam' AND name='frame1.jpg'`).Scan(&n)
	if n != 1 {
		t.Fatal("file not ingested")
	}
	if err := sc.Remove("/2026/frame1.jpg"); err == nil {
		t.Fatal("device must not be able to delete archived files")
	}
	if _, err := sc.Open("/2026/frame1.jpg"); err == nil {
		t.Fatal("device must not read back")
	}
}

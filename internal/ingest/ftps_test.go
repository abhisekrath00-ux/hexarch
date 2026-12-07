package ingest

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hexmon/hexarch/internal/core"
	"github.com/hexmon/hexarch/internal/tlsutil"
)

type ftpClient struct {
	c net.Conn
	r *bufio.Reader
	t *testing.T
}

func (f *ftpClient) read() (int, string) {
	f.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var code int
	var text string
	for {
		l, err := f.r.ReadString('\n')
		if err != nil {
			f.t.Fatalf("read: %v", err)
		}
		l = strings.TrimRight(l, "\r\n")
		if len(l) >= 4 && l[3] == ' ' {
			code, _ = strconv.Atoi(l[:3])
			text = l[4:]
			return code, text
		}
	}
}
func (f *ftpClient) cmd(s string) (int, string) {
	fmt.Fprintf(f.c, "%s\r\n", s)
	return f.read()
}

func TestFTPSIngest(t *testing.T) {
	root := t.TempDir()
	cfg := &core.Config{NodeID: "n", DataDir: filepath.Join(root, "d"), DiskGlobs: []string{filepath.Join(root, "disks", "b*")}, AllowNonMountpoint: true,
		Ingest: []core.IngestEndpoint{{Name: "scan", Port: 22872, Project: "Scan", Enabled: true, Bind: "127.0.0.1", Protocol: "ftps"}}}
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
	if err := tlsutil.Ensure(filepath.Join(cfg.DataDir, "tls"), []string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	a.Start()
	defer a.Close()
	for _, c := range a.ScanCandidates() {
		a.InitializeDisk(core.InitDiskReq{Path: c.Path}, "admin")
	}
	ds := a.ListDisks(false)
	a.CreateSet("P1", []string{ds[0].DiskID, ds[1].DiskID}, "", "admin")
	a.SetIngestCred("scan", "scan1", "Secret-pass-1", "Scan")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go (&Server{App: a}).Run(ctx)
	time.Sleep(500 * time.Millisecond)

	dial := func() *ftpClient {
		c, err := net.Dial("tcp", "127.0.0.1:22872")
		if err != nil {
			t.Fatal(err)
		}
		f := &ftpClient{c: c, r: bufio.NewReader(c), t: t}
		f.read()
		return f
	}
	upgrade := func(f *ftpClient) {
		if code, _ := f.cmd("AUTH TLS"); code != 234 {
			t.Fatalf("AUTH TLS: %d", code)
		}
		tc := tls.Client(f.c, &tls.Config{InsecureSkipVerify: true})
		if err := tc.Handshake(); err != nil {
			t.Fatal(err)
		}
		f.c, f.r = tc, bufio.NewReader(tc)
	}

	// plain login must be refused before TLS
	f := dial()
	if code, _ := f.cmd("USER scan1"); code != 530 {
		t.Fatalf("login without TLS allowed: %d", code)
	}
	f.c.Close()

	// wrong password
	f = dial()
	upgrade(f)
	f.cmd("USER scan1")
	if code, _ := f.cmd("PASS wrong"); code != 530 {
		t.Fatalf("bad password accepted: %d", code)
	}
	f.c.Close()

	// good upload
	f = dial()
	upgrade(f)
	f.cmd("USER scan1")
	if code, _ := f.cmd("PASS Secret-pass-1"); code != 230 {
		t.Fatalf("login failed: %d", code)
	}
	f.cmd("PBSZ 0")
	if code, _ := f.cmd("PROT P"); code != 200 {
		t.Fatal("PROT P")
	}
	f.cmd("TYPE I")
	store := func(name, body string) int {
		code, txt := f.cmd("EPSV")
		if code != 229 {
			t.Fatalf("EPSV: %d %s", code, txt)
		}
		port := txt[strings.Index(txt, "|||")+3 : strings.LastIndex(txt, "|")]
		fmt.Fprintf(f.c, "STOR %s\r\n", name)
		dc, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		if c, _ := f.read(); c != 150 {
			t.Fatalf("STOR not accepted: %d", c)
		}
		tc := tls.Client(dc, &tls.Config{InsecureSkipVerify: true})
		if err := tc.Handshake(); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tc, body)
		tc.Close()
		c, _ := f.read()
		return c
	}
	body := strings.Repeat("scan-data-", 50000)
	if c := store("page1.pdf", body); c != 226 {
		t.Fatalf("store reply %d", c)
	}
	if c := store("sub/dir/page2.pdf", "small"); c != 226 {
		t.Fatalf("store reply %d", c)
	}
	// no read back, no delete
	for _, cmd := range []string{"RETR page1.pdf", "DELE page1.pdf", "RMD sub", "RNFR page1.pdf"} {
		if code, _ := f.cmd(cmd); code != 550 {
			t.Fatalf("%s allowed: %d", cmd, code)
		}
	}
	f.cmd("QUIT")
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE project='Scan' AND name IN ('page1.pdf','page2.pdf') AND deleted=0`).Scan(&n)
	if n != 2 {
		t.Fatalf("expected 2 files in catalog, got %d", n)
	}
}

func TestPlainFTPOffByDefault(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		root := t.TempDir()
		port := 22881
		if allowed {
			port = 22882
		}
		cfg := &core.Config{NodeID: "n", DataDir: filepath.Join(root, "d"), DiskGlobs: []string{filepath.Join(root, "disks", "b*")}, AllowNonMountpoint: true,
			Ingest: []core.IngestEndpoint{{Name: "old", Port: port, Project: "Old", Enabled: true, Bind: "127.0.0.1", Protocol: "ftp"}}}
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
		if allowed {
			a.DB.SetSetting("ftp_plain_allowed", "true")
		}
		a.Start()
		for _, c := range a.ScanCandidates() {
			a.InitializeDisk(core.InitDiskReq{Path: c.Path}, "admin")
		}
		ds := a.ListDisks(false)
		a.CreateSet("P1", []string{ds[0].DiskID, ds[1].DiskID}, "", "admin")
		a.SetIngestCred("old", "u1", "Secret-pass-1", "Old")
		ctx, cancel := context.WithCancel(context.Background())
		go (&Server{App: a}).Run(ctx)
		time.Sleep(500 * time.Millisecond)
		c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if !allowed {
			if err == nil {
				c.Close()
				t.Fatal("plain FTP listens although ftp_plain_allowed is false")
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			f := &ftpClient{c: c, r: bufio.NewReader(c), t: t}
			f.read()
			f.cmd("USER u1")
			if code, _ := f.cmd("PASS Secret-pass-1"); code != 230 {
				t.Fatalf("plain login %d", code)
			}
			f.cmd("TYPE I")
			code, txt := f.cmd("EPSV")
			if code != 229 {
				t.Fatalf("EPSV %d", code)
			}
			dport := txt[strings.Index(txt, "|||")+3 : strings.LastIndex(txt, "|")]
			fmt.Fprintf(f.c, "STOR plain.txt\r\n")
			dc, _ := net.Dial("tcp", "127.0.0.1:"+dport)
			if c, _ := f.read(); c != 150 {
				t.Fatalf("STOR %d", c)
			}
			io.WriteString(dc, "hello plain")
			dc.Close()
			if c, _ := f.read(); c != 226 {
				t.Fatalf("store reply %d", c)
			}
			var n int
			a.DB.QueryRow(`SELECT count(*) FROM files WHERE project='Old' AND name='plain.txt'`).Scan(&n)
			if n != 1 {
				t.Fatal("plain upload not in catalog")
			}
		}
		cancel()
		a.Close()
	}
}

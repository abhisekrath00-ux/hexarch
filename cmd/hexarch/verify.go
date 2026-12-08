package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

// verify-install runs the checks that need a real machine and prints a report that is easy
// to check: one line per check with a stable ID, a final count and a hash of the report.
func runVerifyInstall(args []string) {
	fs := flag.NewFlagSet("verify-install", flag.ExitOnError)
	base := fs.String("url", "https://127.0.0.1:8443", "server address")
	user := fs.String("user", "", "administrator name (or env HEXARCH_VERIFY_USER)")
	passEnv := fs.String("pass-env", "HEXARCH_VERIFY_PASS", "name of the environment variable holding the administrator password")
	diskDir := fs.String("disk-dir", "", "a folder on an archive disk (for direct disk checks), for example D:\\ARCH1")
	out := fs.String("out", "hexarch-verify-report.txt", "report file")
	expect := fs.String("expect-version", "", "fail if the server version differs")
	wantPG := fs.Bool("expect-postgres", true, "fail if the catalog is not PostgreSQL")
	fs.Parse(args)
	if *user == "" {
		*user = os.Getenv("HEXARCH_VERIFY_USER")
	}
	pass := os.Getenv(*passEnv)

	var lines []string
	pass_, fail_, skip_ := 0, 0, 0
	rec := func(res, id, name, detail string) {
		switch res {
		case "PASS":
			pass_++
		case "FAIL":
			fail_++
		case "SKIP":
			skip_++
		}
		l := fmt.Sprintf("[%s] %s %s", res, id, name)
		if detail != "" {
			l += " | " + detail
		}
		lines = append(lines, l)
		fmt.Println(l)
	}
	chk := func(id, name string, err error, detail string) {
		if err != nil {
			rec("FAIL", id, name, err.Error())
		} else {
			rec("PASS", id, name, detail)
		}
	}
	host, _ := os.Hostname()
	exe, _ := os.Executable()
	exeSum := "unknown"
	if b, err := os.ReadFile(exe); err == nil {
		s := sha256.Sum256(b)
		exeSum = hex.EncodeToString(s[:])
	}
	rec("INFO", "E01", "environment", fmt.Sprintf("os=%s arch=%s go=%s host=%s time=%s", runtime.GOOS, runtime.GOARCH, runtime.Version(), host, time.Now().Format(time.RFC3339)))
	rec("INFO", "E02", "hexarch binary", fmt.Sprintf("version=%s sha256=%s", version, exeSum))

	// ---- direct disk checks
	if *diskDir == "" {
		rec("SKIP", "D00", "direct disk checks", "no -disk-dir given")
	} else {
		diskChecks(*diskDir, rec, chk)
	}

	// ---- server checks
	cl := &http.Client{Timeout: 120 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	api := func(method, path string, body io.Reader, hdr map[string]string, tok string) (int, []byte, error) {
		req, err := http.NewRequest(method, strings.TrimRight(*base, "/")+"/api/v1"+path, body)
		if err != nil {
			return 0, nil, err
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		r, err := cl.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b, nil
	}
	code, b, err := api("GET", "/health", nil, nil, "")
	if err == nil && code != 200 {
		err = fmt.Errorf("status %d", code)
	}
	chk("S01", "server answers /health", err, string(bytes.TrimSpace(b)))
	if err != nil {
		rec("SKIP", "S02", "remaining server checks", "server not reachable")
		finishReport(*out, lines, pass_, fail_, skip_)
		return
	}
	var h struct{ Version string }
	json.Unmarshal(b, &h)
	if *expect != "" {
		var e error
		if h.Version != *expect {
			e = fmt.Errorf("server %s, expected %s", h.Version, *expect)
		}
		chk("S02", "server version is the expected one", e, h.Version)
	}
	code, b, err = api("GET", "/ready", nil, nil, "")
	if err == nil && code != 200 {
		err = fmt.Errorf("status %d: %.200s", code, b)
	}
	chk("S03", "server is ready (catalog, mode, writes, disks)", err, "")
	if *user == "" || pass == "" {
		rec("SKIP", "S04", "signed-in checks", "set -user and the password variable "+*passEnv)
		finishReport(*out, lines, pass_, fail_, skip_)
		return
	}
	lb, _ := json.Marshal(map[string]string{"name": *user, "password": pass})
	code, b, err = api("POST", "/auth/login", bytes.NewReader(lb), map[string]string{"Content-Type": "application/json"}, "")
	var lr struct{ Token string }
	json.Unmarshal(b, &lr)
	if err == nil && (code != 200 || lr.Token == "") {
		err = fmt.Errorf("sign-in refused (status %d)", code)
	}
	chk("S04", "administrator can sign in", err, "")
	if lr.Token == "" {
		finishReport(*out, lines, pass_, fail_, skip_)
		return
	}
	tok := lr.Token
	get := func(path string, v any) error {
		c, b, err := api("GET", path, nil, nil, tok)
		if err != nil {
			return err
		}
		if c != 200 {
			return fmt.Errorf("%s: status %d", path, c)
		}
		if v != nil {
			return json.Unmarshal(b, v)
		}
		return nil
	}
	var me struct {
		Database string
		Version  string
	}
	err = get("/me", &me)
	if err == nil && *wantPG && me.Database != "postgresql" {
		err = fmt.Errorf("catalog is %q, PostgreSQL expected", me.Database)
	}
	chk("S05", "catalog database is PostgreSQL", err, me.Database)

	var disks []struct {
		DiskID string `json:"disk_id"`
		State  string
		SetID  string `json:"set_id"`
		Mount  string `json:"mount_path"`
	}
	err = get("/disks", &disks)
	online := 0
	for _, d := range disks {
		if d.State == "ONLINE" {
			online++
		}
	}
	if err == nil && online == 0 {
		err = fmt.Errorf("no online disk")
	}
	chk("S06", "at least one archive disk is online", err, fmt.Sprintf("%d disks, %d online", len(disks), online))
	var sets []map[string]any
	err = get("/sets", &sets)
	if err == nil && len(sets) == 0 {
		err = fmt.Errorf("no storage set")
	}
	chk("S07", "at least one storage set exists", err, fmt.Sprintf("%d sets", len(sets)))

	// upload and read back
	up := func(name string, data []byte) (string, error) {
		q := url.Values{"project": {"VerifyInstall"}, "name": {name}}
		c, b, err := api("POST", "/files?"+q.Encode(), bytes.NewReader(data), map[string]string{"Content-Type": "application/octet-stream"}, tok)
		if err != nil {
			return "", err
		}
		if c != 200 && c != 201 {
			return "", fmt.Errorf("upload status %d: %.200s", c, b)
		}
		var f struct {
			ID     string
			Sha256 string
		}
		json.Unmarshal(b, &f)
		want := sha256.Sum256(data)
		if f.Sha256 != hex.EncodeToString(want[:]) {
			return f.ID, fmt.Errorf("server hash %s differs from local hash", f.Sha256)
		}
		return f.ID, nil
	}
	down := func(id string, hdr map[string]string) ([]byte, int, error) {
		c, b, err := api("GET", "/files/"+id+"/download", nil, hdr, tok)
		return b, c, err
	}
	for _, size := range []int{1 << 20, 24 << 20} {
		data := make([]byte, size)
		rand.Read(data)
		name := fmt.Sprintf("verify-%dmb.bin", size>>20)
		t0 := time.Now()
		id, err := up(name, data)
		if err == nil {
			var got []byte
			got, _, err = down(id, nil)
			if err == nil && !bytes.Equal(got, data) {
				err = fmt.Errorf("downloaded bytes differ")
			}
		}
		chk(fmt.Sprintf("S08-%dMB", size>>20), fmt.Sprintf("upload %d MB, download, bytes identical", size>>20), err, fmt.Sprintf("%.1fs", time.Since(t0).Seconds()))
	}
	// range read
	{
		data := make([]byte, 3<<20)
		rand.Read(data)
		id, err := up("verify-range.bin", data)
		if err == nil {
			got, c, e2 := down(id, map[string]string{"Range": "bytes=1000-1999"})
			if e2 != nil {
				err = e2
			} else if c != 206 || !bytes.Equal(got, data[1000:2000]) {
				err = fmt.Errorf("status %d, range bytes differ", c)
			}
		}
		chk("S09", "range read returns the right bytes", err, "")
	}
	// Windows-hostile names
	names := []string{"CON.txt", "report: final?.txt", "trailing-dot.", "ünïcødé-文件.txt", strings.Repeat("x", 150) + ".txt", "Case.txt", "case.txt"}
	var nerr []string
	for _, n := range names {
		data := []byte("name test " + n)
		id, err := up(n, data)
		if err == nil {
			var got []byte
			got, _, err = down(id, nil)
			if err == nil && !bytes.Equal(got, data) {
				err = fmt.Errorf("bytes differ")
			}
		}
		if err != nil {
			nerr = append(nerr, fmt.Sprintf("%.20q: %v", n, err))
		}
	}
	var e error
	if len(nerr) > 0 {
		e = fmt.Errorf("%s", strings.Join(nerr, "; "))
	}
	chk("S10", "Windows-hostile file names store and read back", e, fmt.Sprintf("%d names", len(names)))
	// a path over the Windows limit must be refused cleanly, not stored
	{
		q := url.Values{"project": {"VerifyInstall"}, "name": {strings.Repeat("y", 300) + ".txt"}}
		c, _, err := api("POST", "/files?"+q.Encode(), strings.NewReader("x"), map[string]string{"Content-Type": "application/octet-stream"}, tok)
		if err == nil && c != 400 {
			err = fmt.Errorf("status %d, expected a clean refusal (400)", c)
		}
		chk("S10b", "a path over the Windows limit is refused with a clear error", err, "")
	}
	// audit chain
	var av struct {
		Intact   bool
		Records  int
		BrokenAt int `json:"broken_at"`
	}
	err = get("/audit/verify", &av)
	if err == nil && !av.Intact {
		err = fmt.Errorf("audit chain broken at %d", av.BrokenAt)
	}
	chk("S11", "audit hash chain is intact", err, fmt.Sprintf("%d records", av.Records))
	// standalone readability
	c, sb, err := api("POST", "/standalone/check", strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"}, tok)
	if err == nil && c != 200 {
		err = fmt.Errorf("status %d", c)
	}
	var sr []struct {
		DiskID     string `json:"disk_id"`
		Filesystem struct {
			Type string
			NTFS bool
		}
		Missing []any
		Damaged []any
		Windows []any `json:"windows_name_problems"`
	}
	if err == nil {
		json.Unmarshal(sb, &sr)
		if len(sr) == 0 {
			err = fmt.Errorf("no disk was checked")
		}
		for _, r := range sr {
			if len(r.Missing) > 0 || len(r.Damaged) > 0 || len(r.Windows) > 0 {
				err = fmt.Errorf("disk %s: %d missing, %d damaged, %d name problems", r.DiskID, len(r.Missing), len(r.Damaged), len(r.Windows))
			}
		}
	}
	chk("S12", "every disk is readable on its own (no missing or damaged files)", err, fmt.Sprintf("%d disks", len(sr)))
	if runtime.GOOS == "windows" {
		var bad []string
		for _, r := range sr {
			if !r.Filesystem.NTFS {
				bad = append(bad, r.DiskID+"="+r.Filesystem.Type)
			}
		}
		var e error
		if len(bad) > 0 {
			e = fmt.Errorf("not NTFS: %s", strings.Join(bad, ", "))
		}
		chk("S13", "every archive disk is NTFS", e, "")
	} else {
		rec("SKIP", "S13", "every archive disk is NTFS", "run on Windows")
	}
	var al []struct{ Level string }
	err = get("/alerts?state=open", &al)
	crit := 0
	for _, a := range al {
		if strings.EqualFold(a.Level, "CRITICAL") {
			crit++
		}
	}
	if err == nil && crit > 0 {
		err = fmt.Errorf("%d critical alert(s) open", crit)
	}
	chk("S14", "no critical alert is open", err, fmt.Sprintf("%d open alerts", len(al)))
	finishReport(*out, lines, pass_, fail_, skip_)
}

func finishReport(out string, lines []string, p, f, s int) {
	sum := fmt.Sprintf("SUMMARY pass=%d fail=%d skip=%d", p, f, s)
	body := strings.Join(lines, "\n") + "\n" + sum + "\n"
	h := sha256.Sum256([]byte(body))
	end := "REPORT-SHA256 " + hex.EncodeToString(h[:])
	fmt.Println(sum)
	fmt.Println(end)
	os.WriteFile(out, []byte(body+end+"\n"), 0o644)
	fmt.Println("report written to", out)
	if f > 0 {
		os.Exit(1)
	}
}

func diskChecks(dir string, rec func(res, id, name, detail string), chk func(id, name string, err error, detail string)) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		chk("D01", "disk folder exists", fmt.Errorf("%s is not a folder", dir), "")
		return
	}
	work := filepath.Join(dir, fmt.Sprintf("hexarch-verify-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(work, 0o755); err != nil {
		chk("D01", "disk folder is writable", err, "")
		return
	}
	defer os.RemoveAll(work)
	chk("D01", "disk folder is writable", nil, dir)
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(dir)
		o, err := exec.Command("fsutil", "fsinfo", "volumeinfo", vol+`\`).CombinedOutput()
		fsn := ""
		for _, l := range strings.Split(string(o), "\n") {
			if strings.Contains(l, "File System Name") {
				fsn = strings.TrimSpace(l[strings.Index(l, ":")+1:])
			}
		}
		if err == nil && fsn != "NTFS" {
			err = fmt.Errorf("file system is %q", fsn)
		}
		if err != nil && fsn == "" {
			err = fmt.Errorf("fsutil failed (run as administrator): %v", err)
		}
		chk("D02", "disk volume is NTFS", err, fsn)
	} else {
		rec("SKIP", "D02", "disk volume is NTFS", "run on Windows")
	}
	// write 64 MB, flush, read back
	data := make([]byte, 64<<20)
	rand.Read(data)
	p := filepath.Join(work, "big.bin")
	t0 := time.Now()
	f, err := os.Create(p)
	if err == nil {
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		f.Close()
	}
	wt := time.Since(t0).Seconds()
	var back []byte
	t1 := time.Now()
	if err == nil {
		back, err = os.ReadFile(p)
	}
	rt := time.Since(t1).Seconds()
	if err == nil && !bytes.Equal(back, data) {
		err = fmt.Errorf("read-back bytes differ")
	}
	chk("D03", "write 64 MB, flush, read back identical", err, fmt.Sprintf("write %.0f MB/s, read %.0f MB/s (read may come from cache)", 64/wt, 64/rt))
	// names: SafeName output must be creatable here
	bad := []string{}
	for _, n := range []string{"CON", "NUL.txt", "a:b?.txt", "trailing.", "trailing ", "x<y>z|w.txt", strings.Repeat("n", 300)} {
		sn := core.SafeName(n)
		fp := filepath.Join(work, sn)
		if err := os.WriteFile(fp, []byte("x"), 0o644); err != nil {
			bad = append(bad, fmt.Sprintf("%.12q->%.12q: %v", n, sn, err))
			continue
		}
		if _, err := os.Stat(fp); err != nil {
			bad = append(bad, fmt.Sprintf("%.12q: not found after write", n))
		}
	}
	var e error
	if len(bad) > 0 {
		e = fmt.Errorf("%s", strings.Join(bad, "; "))
	}
	chk("D04", "names changed by SafeName can be created on this disk", e, "")
	// path of 240 characters (HexArch limit)
	long := work
	for len(long)-len(dir) < 230 {
		long = filepath.Join(long, strings.Repeat("d", 40))
	}
	err = os.MkdirAll(long, 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(long, "f.txt"), []byte("x"), 0o644)
	}
	chk("D05", "a path of about 240 characters can be created", err, fmt.Sprintf("%d characters", len(filepath.Join(long, "f.txt"))))
	// case behaviour
	os.WriteFile(filepath.Join(work, "CaseTest.txt"), []byte("a"), 0o644)
	_, e1 := os.Stat(filepath.Join(work, "casetest.TXT"))
	same := e1 == nil
	if runtime.GOOS == "windows" {
		var e error
		if !same {
			e = fmt.Errorf("names differing only in case are different files; NTFS default is case-insensitive")
		}
		chk("D06", "names differing only in case are the same file", e, "")
	} else {
		rec("INFO", "D06", "case sensitivity of this folder", fmt.Sprintf("case-insensitive=%v", same))
	}
	rec("INFO", "D07", "disk speed note", "run `hexarch bench -dir "+dir+"` for the sustained write rate (target 200 Mbps = 25 MB/s per stream)")
}

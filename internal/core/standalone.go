package core

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Standalone readability check: can this ONE disk be pulled out, plugged into a Windows PC, and give back
// every file of its set as a plain folder tree, with no database and no HexArch?

type StandaloneItem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type StandaloneReport struct {
	DiskID       string           `json:"disk_id"`
	SetID        string           `json:"set_id"`
	Role         string           `json:"role"`
	State        string           `json:"state"`
	FS           FSInfo           `json:"filesystem"`
	CheckedAt    int64            `json:"checked_at"`
	Deep         bool             `json:"deep"`
	Expected     int              `json:"expected_files"`
	Present      int              `json:"present"`
	PresentByte  int64            `json:"present_bytes"`
	Versions     int              `json:"older_versions_present"`
	Pending      int              `json:"pending_copy"`
	Missing      []StandaloneItem `json:"missing"`
	Damaged      []StandaloneItem `json:"damaged"`
	Encrypted    int              `json:"encrypted_needs_tool"`
	NTFSIssues   []StandaloneItem `json:"windows_name_problems"`
	Extra        int              `json:"extra_files_not_in_catalog"`
	TrashHidden  int              `json:"deleted_in_trash_hidden"`
	DataComplete bool             `json:"data_complete"`
	OK           bool             `json:"ok"`
	Verdict      string           `json:"verdict"`
	Notes        []string         `json:"notes"`
}

const windowsMaxPath = 259

func ntfsProblem(rel string) string {
	if len(rel)+len("X:\\Data\\") > windowsMaxPath {
		return fmt.Sprintf("path is %d characters, Windows stops at 259 unless long paths are enabled", len(rel)+8)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" {
			return "empty folder name"
		}
		if badChars.MatchString(seg) {
			return "name has a character Windows does not allow: " + seg
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return "name ends with a dot or space: " + seg
		}
		base := strings.ToUpper(strings.TrimSuffix(seg, filepath.Ext(seg)))
		if reserved[base] {
			return "reserved Windows name: " + seg
		}
	}
	return ""
}

// StandaloneCheck compares one disk with the catalog. deep also re-reads every file and checks its checksum.
func (a *App) StandaloneCheck(diskID string, deep bool) (*StandaloneReport, error) {
	d, err := a.GetDisk(diskID)
	if err != nil || d == nil {
		return nil, fmt.Errorf("unknown disk %s", diskID)
	}
	r := &StandaloneReport{DiskID: d.DiskID, SetID: d.SetID, Role: d.Role, State: d.State, CheckedAt: now(), Deep: deep, Missing: []StandaloneItem{}, Damaged: []StandaloneItem{}, NTFSIssues: []StandaloneItem{}, Notes: []string{}}
	r.FS = FileSystemOf(d.MountPath)
	if d.SetID == "" {
		r.Verdict = "This disk is not in a set (role " + d.Role + "), so it holds no archive data."
		r.OK = true
		return r, nil
	}
	if _, err := os.Stat(filepath.Join(d.MountPath, "Data")); err != nil {
		r.Verdict = "The Data folder is not reachable on this disk."
		return r, nil
	}
	type row struct {
		id, rel, state, sha string
		size                int64
		enc, cur            bool
	}
	rows, err := a.DB.Query(`SELECT f.id,f.relpath,f.size,f.enc,f.is_current,f.sha256,COALESCE(c.state,'') FROM files f LEFT JOIN file_copies c ON c.file_id=f.id AND c.disk_id=? WHERE f.set_id=? AND f.deleted=0 ORDER BY f.relpath`, d.DiskID, d.SetID)
	if err != nil {
		return nil, err
	}
	var list []row
	for rows.Next() {
		var x row
		var enc, cur int
		rows.Scan(&x.id, &x.rel, &x.size, &enc, &cur, &x.sha, &x.state)
		x.enc, x.cur = enc == 1, cur == 1
		list = append(list, x)
	}
	rows.Close()
	known := map[string]bool{}
	lower := map[string]string{}
	for _, x := range list {
		r.Expected++
		known[x.rel] = true
		if p := ntfsProblem(x.rel); p != "" {
			r.NTFSIssues = append(r.NTFSIssues, StandaloneItem{x.rel, p})
		}
		if o, dup := lower[strings.ToLower(x.rel)]; dup && o != x.rel {
			r.NTFSIssues = append(r.NTFSIssues, StandaloneItem{x.rel, "differs only by upper/lower case from " + o + ", Windows treats them as one name"})
		}
		lower[strings.ToLower(x.rel)] = x.rel
		if x.state == "pending" || x.state == "" {
			r.Pending++
			r.Missing = append(r.Missing, StandaloneItem{x.rel, "copy to this disk is still pending (disk was offline when the file arrived)"})
			continue
		}
		p := filepath.Join(d.MountPath, "Data", filepath.FromSlash(x.rel))
		st, err := os.Stat(p)
		if err != nil {
			r.Missing = append(r.Missing, StandaloneItem{x.rel, "file is not on this disk"})
			continue
		}
		if st.Size() != x.size {
			r.Damaged = append(r.Damaged, StandaloneItem{x.rel, fmt.Sprintf("size %d, expected %d", st.Size(), x.size)})
			continue
		}
		if deep {
			if sum, _, e := hashFile(p); e != nil || sum != x.sha {
				r.Damaged = append(r.Damaged, StandaloneItem{x.rel, "checksum does not match"})
				continue
			}
		}
		r.Present++
		r.PresentByte += x.size
		if !x.cur {
			r.Versions++
		}
		if x.enc {
			r.Encrypted++
		}
	}
	// files on the disk the catalog does not know, and trash
	filepath.Walk(filepath.Join(d.MountPath, "Data"), func(p string, i os.FileInfo, e error) error {
		if e == nil && !i.IsDir() {
			rel, _ := filepath.Rel(filepath.Join(d.MountPath, "Data"), p)
			if !known[filepath.ToSlash(rel)] {
				r.Extra++
			}
		}
		return nil
	})
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE set_id=? AND deleted=1`, d.SetID).Scan(&r.TrashHidden)
	if !r.FS.NTFS {
		r.Notes = append(r.Notes, "Filesystem is "+r.FS.Type+": Windows can read only NTFS (or exFAT/FAT) disks without extra software.")
	}
	if r.Encrypted > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("%d file(s) are encrypted: they show in the folder tree but open only with the free decrypt tool and the password.", r.Encrypted))
	}
	if r.TrashHidden > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("%d deleted file(s) wait in _ARCHIVE\\trash. They are not in the Data tree by design.", r.TrashHidden))
	}
	if r.Extra > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("%d file(s) in Data are not in the catalog (copied in by hand?). They are harmless.", r.Extra))
	}
	if d.State != "ONLINE" {
		r.Notes = append(r.Notes, "Disk state is "+d.State+".")
	}
	r.DataComplete = len(r.Missing) == 0 && len(r.Damaged) == 0 && len(r.NTFSIssues) == 0
	r.OK = r.DataComplete && r.FS.NTFS
	switch {
	case r.OK && r.Encrypted == 0:
		r.Verdict = fmt.Sprintf("PASS: all %d files of set %s are on this disk as plain files.", r.Expected, d.SetID)
	case r.OK:
		r.Verdict = fmt.Sprintf("PASS WITH NOTE: all %d files are on this disk; %d need the decrypt tool and the password.", r.Expected, r.Encrypted)
	case r.DataComplete:
		r.Verdict = fmt.Sprintf("FAIL: all %d files are on this disk, but its filesystem is %s and Windows cannot read it without extra software.", r.Expected, r.FS.Type)
	default:
		r.Verdict = fmt.Sprintf("FAIL: %d missing or pending, %d damaged, %d name problems. See the lists.", len(r.Missing), len(r.Damaged), len(r.NTFSIssues))
	}
	return r, nil
}

const windowsReadme = `READ ME FIRST - HEXARCH ARCHIVE DISK (Windows)
==============================================
Disk:  %s      Set: %s      Role: %s
Written: %s

This disk is a normal NTFS disk. You do NOT need HexArch, a database or a network to read it.

1. Plug the disk into any Windows PC. Open it in File Explorer.
2. Open the folder  Data . Everything is there as ordinary files:
       Data \ Project \ Document type \ Year \ Month \ Date \ [Device] \ file
   File names are the real names. File dates are the capture dates.
3. Older versions of a file are in a folder called  .versions  next to the file.
4. FILE-LIST.csv (next to this file) lists every file with size, date, checksum, project, tags and
   description. Open it with Excel.
5. This disk holds a complete copy of every file in set %s. %s
6. Deleted files wait in  _ARCHIVE\trash  until they are purged. They are not in Data.
7. Do not rename or move things inside  _ARCHIVE .  Reading is always safe. Copy files out freely.

If a file starts with the letters HXAE it is encrypted. Use  _ARCHIVE\tools\hexarch-decrypt.exe
(on Windows: hexarch-decrypt.exe decrypt -in <file or folder> -out <folder>) with the password.
The key ring file is  _ARCHIVE\keyring.json .

Last standalone check: %s
`

// WriteStandaloneArtifacts writes the Windows README and the plain-text file list to the disk root.
func (a *App) WriteStandaloneArtifacts(diskID string, rep *StandaloneReport) error {
	d, err := a.GetDisk(diskID)
	if err != nil {
		return err
	}
	if d.SetID == "" || d.MountPath == "" {
		return nil
	}
	copies := "A second disk of the set holds an identical copy."
	if n := len(a.setMemberIDs(d.SetID)); n >= 3 {
		copies = fmt.Sprintf("The other %d disks of the set hold identical copies.", n-1)
	}
	last := "not run yet"
	if rep != nil {
		last = time.Unix(rep.CheckedAt, 0).Format("2006-01-02 15:04") + "  " + rep.Verdict
	}
	txt := fmt.Sprintf(windowsReadme, d.DiskID, d.SetID, d.Role, time.Now().Format("2006-01-02 15:04"), d.SetID, copies, last)
	txt = strings.ReplaceAll(txt, "\n", "\r\n")
	if err := WriteFileAtomic(filepath.Join(d.MountPath, "READ ME FIRST (Windows).txt"), []byte(txt), 0o644); err != nil {
		return err
	}
	rows, err := a.DB.Query(`SELECT relpath,name,orig_name,size,plain_size,acq_date,upload_ts,version,is_current,enc,sha256,project,doctype,device,tags,description FROM files WHERE set_id=? AND deleted=0 ORDER BY relpath`, d.SetID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&buf)
	w.Write([]string{"path (under Data)", "name", "original name", "size bytes", "size when decrypted", "capture date", "stored at", "version", "current", "encrypted", "sha256 of stored file", "project", "type", "device", "tags", "description"})
	for rows.Next() {
		var rel, name, orig, sha, proj, dt, dev, tags, desc, acq string
		var size, plain, ts int64
		var ver, cur, enc int
		rows.Scan(&rel, &name, &orig, &size, &plain, &acq, &ts, &ver, &cur, &enc, &sha, &proj, &dt, &dev, &tags, &desc)
		yn := func(i int) string {
			if i == 1 {
				return "yes"
			}
			return "no"
		}
		w.Write([]string{strings.ReplaceAll(rel, "/", "\\"), name, orig, fmt.Sprint(size), fmt.Sprint(plain), acq, time.Unix(ts, 0).Format("2006-01-02 15:04:05"), fmt.Sprint(ver), yn(cur), yn(enc), sha, proj, dt, dev, tags, desc})
	}
	w.Flush()
	return WriteFileAtomic(filepath.Join(d.MountPath, "FILE-LIST.csv"), buf.Bytes(), 0o644)
}

func (a *App) setMemberIDs(setID string) []string {
	var out []string
	rows, err := a.DB.Query(`SELECT disk_id FROM disks WHERE set_id=? AND retired=0`, setID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		rows.Scan(&id)
		out = append(out, id)
	}
	return out
}

// StandaloneCheckAll checks every set disk, stores the result and refreshes the files on the disk.
func (a *App) StandaloneCheckAll(deep bool, user string) []*StandaloneReport {
	var out []*StandaloneReport
	for _, d := range a.ListDisks(false) {
		if d.SetID == "" || d.State == "MISSING" || d.State == "FAILED" {
			continue
		}
		rep, err := a.StandaloneCheck(d.DiskID, deep)
		if err != nil || rep == nil {
			continue
		}
		a.WriteStandaloneArtifacts(d.DiskID, rep)
		b, _ := json.Marshal(rep)
		a.DB.SetMeta("standalone."+d.DiskID, string(b))
		if rep.OK {
			a.ClearAlert("standalone." + d.DiskID)
		} else {
			a.Alert("WARNING", "standalone.fail", d.DiskID, "Disk "+d.DiskID+" would not give back all data on its own: "+rep.Verdict, "Open Storage sets, run the standalone check, and fix the listed items (resync the disk if copies are pending).", "standalone."+d.DiskID)
		}
		out = append(out, rep)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DiskID < out[j].DiskID })
	a.Audit(user, "", "standalone.check", "", "ok", fmt.Sprintf("%d disks, deep=%v", len(out), deep))
	return out
}

// LastStandalone returns the stored result of the last check per disk.
func (a *App) LastStandalone() map[string]*StandaloneReport {
	out := map[string]*StandaloneReport{}
	for _, d := range a.ListDisks(false) {
		if raw := a.DB.GetMeta("standalone." + d.DiskID); raw != "" {
			var r StandaloneReport
			if json.Unmarshal([]byte(raw), &r) == nil {
				out[d.DiskID] = &r
			}
		}
	}
	return out
}

// RefreshStandalone checks the disks of one set and rewrites their README and file list.
func (a *App) RefreshStandalone(setID string) {
	for _, d := range a.ListDisks(false) {
		if d.SetID != setID || d.State == "MISSING" || d.State == "FAILED" {
			continue
		}
		if rep, err := a.StandaloneCheck(d.DiskID, false); err == nil {
			a.WriteStandaloneArtifacts(d.DiskID, rep)
			b, _ := json.Marshal(rep)
			a.DB.SetMeta("standalone."+d.DiskID, string(b))
			if !rep.OK {
				a.Alert("WARNING", "standalone.fail", d.DiskID, "Disk "+d.DiskID+" would not give back all data on its own: "+rep.Verdict, "Run the standalone check on Storage sets.", "standalone."+d.DiskID)
			} else {
				a.ClearAlert("standalone." + d.DiskID)
			}
		}
	}
}

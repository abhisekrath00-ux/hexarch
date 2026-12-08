package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const FormatVersion = 1

// DiskMeta is the content of _ARCHIVE/disk.json. A disk is understood from
// this file alone, so it can be moved to any slot or any server.
type DiskMeta struct {
	FormatVersion int      `json:"format_version"`
	DiskID        string   `json:"disk_id"`
	Serial        string   `json:"serial"`
	Model         string   `json:"model"`
	SizeBytes     uint64   `json:"size_bytes"`
	SetID         string   `json:"set_id"`
	Role          string   `json:"role"` // A, B, C, spare, free
	Profile       string   `json:"profile"`
	Generation    int64    `json:"generation"`
	OwnerNode     string   `json:"owner_node"`
	Epoch         int64    `json:"epoch"`
	Created       string   `json:"created"`
	Software      string   `json:"software"`
	Label         string   `json:"label"`
	EncMode       string   `json:"enc_mode"`
	SetMembers    []string `json:"set_members,omitempty"`
}

func NewID() string {
	b := make([]byte, 12)
	rand.Read(b)
	t := time.Now().UnixMilli()
	for i := 5; i >= 0; i-- {
		b[i] = byte(t)
		t >>= 8
	}
	return hex.EncodeToString(b)
}

func metaPath(root string) string { return filepath.Join(root, "_ARCHIVE", "disk.json") }

func ReadDiskMeta(root string) (*DiskMeta, error) {
	b, err := os.ReadFile(metaPath(root))
	if err != nil {
		return nil, err
	}
	var m DiskMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("disk.json corrupt: %w", err)
	}
	if m.DiskID == "" {
		return nil, errors.New("disk.json has no disk id")
	}
	return &m, nil
}

// WriteFileAtomic writes via a temp file in the same directory, fsyncs and renames.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	tmp.Close()
	os.Chmod(name, perm)
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	syncDir(dir)
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

func WriteDiskMeta(root string, m *DiskMeta) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	return WriteFileAtomic(metaPath(root), b, 0o644)
}

const readmeRecovery = `HEXARCH ARCHIVE DISK - HOW TO USE THIS DISK WITHOUT THE SOFTWARE
=================================================================
This disk is a normal NTFS (or ext4) disk. Plug it into any computer and open the
folder "Data". Every file is stored as an ordinary file, in folders:

    Data / <Project or user> / <Document type> / <Year> / <Month> / <Date> / [device] / file

Every other disk in the same set holds an identical copy. Disk ID:  %s
Set: %s   Role: %s

Older versions of a file are in ".versions" folders next to it.
Folder "_ARCHIVE" holds HexArch's own records (manifests, tags, keyring). Do not edit it.

If files are encrypted (extension unchanged, content starts with "HXAE"), use the free
tool in _ARCHIVE/tools (hexarch-decrypt) together with _ARCHIVE/keyring.json and your key.

To recover a whole archive: install HexArch on a new server, attach these disks,
and run:  hexarch takeover   (rebuilds the catalog from _ARCHIVE/manifest).
`

// InitDiskDir prepares an empty disk directory.
func InitDiskDir(root string, m *DiskMeta) error {
	for _, d := range []string{"Data", "_ARCHIVE/manifest", "_ARCHIVE/tags", "_ARCHIVE/trash", "_ARCHIVE/tmp", "_ARCHIVE/tools", "_ARCHIVE/catalog-backup"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			return err
		}
	}
	if err := WriteDiskMeta(root, m); err != nil {
		return err
	}
	txt := fmt.Sprintf(readmeRecovery, m.DiskID, m.SetID, m.Role)
	return WriteFileAtomic(filepath.Join(root, "_ARCHIVE", "README_RECOVERY.txt"), []byte(txt), 0o644)
}

// Candidate is a directory that may be, or may become, an archive disk.
type Candidate struct {
	Path       string    `json:"path"`
	Meta       *DiskMeta `json:"meta,omitempty"`
	Total      uint64    `json:"total_bytes"`
	Free       uint64    `json:"free_bytes"`
	Mounted    bool      `json:"is_mount_point"`
	Empty      bool      `json:"empty"`
	Known      bool      `json:"known"`
	HasForeign bool      `json:"has_foreign_data"`
	Bay        int       `json:"bay"`
	FS         FSInfo    `json:"filesystem"`
}

var bayRe = regexp.MustCompile(`(?i)(?:bay|slot|disk)[-_]?(\d+)`)

func (a *App) bayFromPath(p string) int {
	re := bayRe
	if a.Cfg.BayRegex != "" {
		if r, err := regexp.Compile(a.Cfg.BayRegex); err == nil {
			re = r
		}
	}
	if m := re.FindStringSubmatch(filepath.Base(p)); len(m) > 1 {
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		return n
	}
	return 0
}

// ScanCandidates lists every directory matching the configured disk globs.
func (a *App) ScanCandidates() []Candidate {
	seen := map[string]bool{}
	var out []Candidate
	for _, g := range a.Cfg.DiskGlobs {
		matches, _ := filepath.Glob(g)
		sort.Strings(matches)
		for _, p := range matches {
			st, err := os.Stat(p)
			if err != nil || !st.IsDir() || seen[p] {
				continue
			}
			seen[p] = true
			c := Candidate{Path: p, Mounted: isMountPoint(p) || a.Cfg.AllowNonMountpoint, Bay: a.bayFromPath(p)}
			c.Total, c.Free, _ = diskUsage(p)
			c.FS = FileSystemOf(p)
			if m, err := ReadDiskMeta(p); err == nil {
				c.Meta = m
				var n int
				a.DB.QueryRow(`SELECT count(*) FROM disks WHERE disk_id=?`, m.DiskID).Scan(&n)
				c.Known = n > 0
			} else {
				ents, _ := os.ReadDir(p)
				real := 0
				for _, e := range ents {
					if e.Name() == "lost+found" || strings.HasPrefix(e.Name(), ".") || e.Name() == "System Volume Information" || e.Name() == "$RECYCLE.BIN" {
						continue
					}
					real++
				}
				c.Empty = real == 0
				c.HasForeign = real > 0
			}
			out = append(out, c)
		}
	}
	return out
}

func (a *App) nextDiskID() string {
	n := a.DB.MetaInt("disk_counter") + 1
	a.DB.SetMeta("disk_counter", fmt.Sprint(n))
	return fmt.Sprintf("D-%d-%04d", time.Now().Year(), n)
}

// InitDiskReq is the admin request to turn a blank directory into an archive disk.
type InitDiskReq struct {
	Path    string `json:"path"`
	Role    string `json:"role"`    // free or spare
	Confirm string `json:"confirm"` // required if the directory has other data: must equal "FORMAT <last 4 of path>"
	Serial  string `json:"serial"`
	Model   string `json:"model"`
	Force   bool   `json:"force"`
}

// InitializeDisk registers a blank disk. It never touches a directory that
// has foreign data unless the caller supplies the typed confirmation.
func (a *App) InitializeDisk(req InitDiskReq, user string) (*DiskRec, error) {
	if a.IsStandby() {
		return nil, ErrStandby
	}
	found := false
	var cand Candidate
	for _, c := range a.ScanCandidates() {
		if c.Path == req.Path {
			found, cand = true, c
		}
	}
	if !found {
		return nil, errors.New("path is not one of the configured disk locations")
	}
	if cand.Meta != nil {
		return nil, errors.New("this disk is already a HexArch disk (" + cand.Meta.DiskID + "); use adopt instead")
	}
	if !cand.Mounted {
		return nil, errors.New("path is not a mount point: refusing to initialize a folder on the system disk")
	}
	if _, err := a.CheckFS(req.Path); err != nil {
		return nil, err
	}
	if cand.HasForeign {
		want := "FORMAT " + lastN(filepath.Base(req.Path), 4)
		if req.Confirm != want {
			return nil, fmt.Errorf("directory contains other data. Type %q to confirm; existing files are left untouched", want)
		}
	}
	role := req.Role
	if role == "" {
		role = "free"
	}
	if role != "free" && role != "spare" {
		return nil, errors.New("role must be free or spare")
	}
	id := a.nextDiskID()
	m := &DiskMeta{FormatVersion: FormatVersion, DiskID: id, Serial: req.Serial, Model: req.Model, SizeBytes: cand.Total, Role: role, Created: time.Now().UTC().Format(time.RFC3339), Software: Version, Label: id, OwnerNode: a.Cfg.NodeID, Epoch: a.Epoch()}
	if err := InitDiskDir(req.Path, m); err != nil {
		return nil, err
	}
	if kr := a.keyringJSON(); kr != nil {
		WriteFileAtomic(filepath.Join(req.Path, "_ARCHIVE", "keyring.json"), kr, 0o644)
	}
	a.copyDecryptTool(req.Path)
	if _, err := a.DB.Exec(`INSERT INTO disks(disk_id,serial,model,size_bytes,free_bytes,mount_path,bay,role,state,state_since,first_seen,last_seen,label) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, req.Serial, req.Model, cand.Total, cand.Free, req.Path, a.bayFromPath(req.Path), role, "ONLINE", now(), now(), now(), id); err != nil {
		return nil, err
	}
	a.Audit(user, "", "disk.initialize", id, "ok", req.Path+" role="+role)
	a.Alert("INFO", "disk.added", id, fmt.Sprintf("Disk %s initialized at %s as %s.", id, req.Path, role), "", "")
	return a.GetDisk(id)
}

func lastN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// DiskRec is a catalog row for a disk.
type DiskRec struct {
	DiskID      string  `json:"disk_id"`
	Serial      string  `json:"serial"`
	Model       string  `json:"model"`
	SizeBytes   int64   `json:"size_bytes"`
	FreeBytes   int64   `json:"free_bytes"`
	MountPath   string  `json:"mount_path"`
	Enclosure   string  `json:"enclosure"`
	Bay         int     `json:"bay"`
	Role        string  `json:"role"`
	SetID       string  `json:"set_id"`
	State       string  `json:"state"`
	StateSince  int64   `json:"state_since"`
	FirstSeen   int64   `json:"first_seen"`
	LastSeen    int64   `json:"last_seen"`
	TempC       float64 `json:"temp_c"`
	PowerOnH    int64   `json:"power_on_hours"`
	SmartStatus string  `json:"smart_status"`
	SmartJSON   string  `json:"smart_json,omitempty"`
	Label       string  `json:"label"`
	SasAddress  string  `json:"sas_address"`
	ErrorCount  int64   `json:"error_count"`
	Notes       string  `json:"notes"`
	Retired     bool    `json:"retired"`
	LocateUntil int64   `json:"locate_until"`
	UsedBytes   int64   `json:"used_bytes"`
	SetRole     string  `json:"set_label"`
	FS          *FSInfo `json:"filesystem,omitempty"`
}

const diskCols = `disk_id,serial,model,size_bytes,free_bytes,mount_path,enclosure,bay,role,set_id,state,COALESCE(state_since,0),COALESCE(first_seen,0),COALESCE(last_seen,0),temp_c,power_on_hours,smart_status,smart_json,label,sas_address,error_count,notes,retired,locate_until`

func scanDisk(sc interface{ Scan(...any) error }) (*DiskRec, error) {
	var d DiskRec
	var ret int
	err := sc.Scan(&d.DiskID, &d.Serial, &d.Model, &d.SizeBytes, &d.FreeBytes, &d.MountPath, &d.Enclosure, &d.Bay, &d.Role, &d.SetID, &d.State, &d.StateSince, &d.FirstSeen, &d.LastSeen, &d.TempC, &d.PowerOnH, &d.SmartStatus, &d.SmartJSON, &d.Label, &d.SasAddress, &d.ErrorCount, &d.Notes, &ret, &d.LocateUntil)
	d.Retired = ret == 1
	d.UsedBytes = d.SizeBytes - d.FreeBytes
	if d.UsedBytes < 0 {
		d.UsedBytes = 0
	}
	if d.SetID != "" {
		d.SetRole = d.SetID + "-" + d.Role
	}
	return &d, err
}

func (a *App) GetDisk(id string) (*DiskRec, error) {
	return scanDisk(a.DB.QueryRow(`SELECT `+diskCols+` FROM disks WHERE disk_id=?`, id))
}

func (a *App) ListDisks(includeRetired bool) []*DiskRec {
	q := `SELECT ` + diskCols + ` FROM disks`
	if !includeRetired {
		q += ` WHERE retired=0`
	}
	q += ` ORDER BY CASE WHEN bay=0 THEN 9999 ELSE bay END, disk_id`
	rows, err := a.DB.Query(q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*DiskRec
	for rows.Next() {
		if d, err := scanDisk(rows); err == nil {
			fi := FileSystemOf(d.MountPath)
			d.FS = &fi
			out = append(out, d)
		}
	}
	return out
}

func (a *App) setDiskState(id, state string) {
	var old string
	a.DB.QueryRow(`SELECT state FROM disks WHERE disk_id=?`, id).Scan(&old)
	if old == state {
		return
	}
	a.DB.Exec(`UPDATE disks SET state=?, state_since=? WHERE disk_id=?`, state, now(), id)
	a.sesFaultLED(id, state)
}

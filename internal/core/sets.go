package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var profileCopies = map[string]int{"P0": 1, "P1": 2, "P2": 3}
var roleLetters = []string{"A", "B", "C"}

func ProfileName(p string) string {
	switch p {
	case "P1":
		return "1:1 Mirror"
	case "P2":
		return "1:2 Triple copy"
	case "P0":
		return "No protection"
	}
	return p
}

type SetRec struct {
	SetID       string     `json:"set_id"`
	Profile     string     `json:"profile"`
	ProfileName string     `json:"profile_name"`
	Copies      int        `json:"copies"`
	State       string     `json:"state"`
	Level       string     `json:"level"` // OK WARNING CRITICAL
	Created     int64      `json:"created"`
	Label       string     `json:"label"`
	LastScrub   int64      `json:"last_scrub"`
	Service     bool       `json:"service_mode"`
	Members     []*DiskRec `json:"members"`
	Healthy     int        `json:"healthy_members"`
	Files       int64      `json:"files"`
	Bytes       int64      `json:"bytes"`
	Pending     int64      `json:"pending_copies"`
	FreeBytes   int64      `json:"free_bytes"`
	SizeBytes   int64      `json:"size_bytes"`
	Rebuild     *JobRec    `json:"rebuild,omitempty"`
}

func (a *App) setMembers(setID string) []*DiskRec {
	rows, err := a.DB.Query(`SELECT `+diskCols+` FROM disks WHERE set_id=? AND retired=0 ORDER BY role`, setID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*DiskRec
	for rows.Next() {
		if d, err := scanDisk(rows); err == nil {
			out = append(out, d)
		}
	}
	return out
}

func diskReadable(d *DiskRec) bool {
	return d.State == "ONLINE" || d.State == "SUSPECT" || d.State == "REBUILDING"
}
func diskHealthy(d *DiskRec) bool { return d.State == "ONLINE" || d.State == "SUSPECT" }

func (a *App) GetSet(id string) (*SetRec, error) {
	var s SetRec
	var sv int
	err := a.DB.QueryRow(`SELECT set_id,profile,state,created,label,last_scrub,service_mode FROM sets WHERE set_id=?`, id).Scan(&s.SetID, &s.Profile, &s.State, &s.Created, &s.Label, &s.LastScrub, &sv)
	if err != nil {
		return nil, err
	}
	s.Service = sv == 1
	a.fillSet(&s)
	return &s, nil
}

func (a *App) fillSet(s *SetRec) {
	s.ProfileName = ProfileName(s.Profile)
	s.Copies = profileCopies[s.Profile]
	s.Members = a.setMembers(s.SetID)
	var minFree int64 = -1
	var minSize int64 = -1
	for _, m := range s.Members {
		if diskHealthy(m) {
			s.Healthy++
		}
		if diskReadable(m) {
			if minFree < 0 || m.FreeBytes < minFree {
				minFree = m.FreeBytes
			}
			if minSize < 0 || m.SizeBytes < minSize {
				minSize = m.SizeBytes
			}
		}
	}
	if minFree > 0 {
		s.FreeBytes = minFree
	}
	if minSize > 0 {
		s.SizeBytes = minSize
	}
	st := a.DB.Cached("set.stats."+s.SetID, 5*time.Second, []string{"files", "file_copies"}, func() any {
		var r [3]int64
		a.DB.QueryRow(`SELECT count(*), COALESCE(sum(size),0) FROM files WHERE set_id=? AND deleted=0`, s.SetID).Scan(&r[0], &r[1])
		a.DB.QueryRow(`SELECT count(*) FROM file_copies fc JOIN files f ON f.id=fc.file_id WHERE f.set_id=? AND fc.state!='ok' AND f.deleted=0`, s.SetID).Scan(&r[2])
		return r
	}).([3]int64)
	s.Files, s.Bytes, s.Pending = st[0], st[1], st[2]
	switch s.State {
	case "HEALTHY", "RESYNC":
		s.Level = "OK"
	case "DEGRADED", "REBUILDING":
		s.Level = "WARNING"
		if s.Healthy <= 1 && s.Copies > 1 {
			s.Level = "CRITICAL"
		}
	default:
		s.Level = "CRITICAL"
	}
	if j := a.activeRebuild(s.SetID); j != nil {
		s.Rebuild = j
	}
}

func (a *App) ListSets() []*SetRec {
	rows, err := a.DB.Query(`SELECT set_id,profile,state,created,label,last_scrub,service_mode FROM sets ORDER BY set_id`)
	if err != nil {
		return nil
	}
	var out []*SetRec
	for rows.Next() {
		var s SetRec
		var sv int
		rows.Scan(&s.SetID, &s.Profile, &s.State, &s.Created, &s.Label, &s.LastScrub, &sv)
		s.Service = sv == 1
		out = append(out, &s)
	}
	rows.Close()
	for _, s := range out {
		a.fillSet(s)
	}
	return out
}

// RecomputeSet derives the set state from its member disks and running jobs.
func (a *App) RecomputeSet(setID string) {
	var profile, old string
	if a.DB.QueryRow(`SELECT profile,state FROM sets WHERE set_id=?`, setID).Scan(&profile, &old) != nil {
		return
	}
	n := profileCopies[profile]
	members := a.setMembers(setID)
	healthy, rebuilding := 0, 0
	for _, m := range members {
		if diskHealthy(m) {
			healthy++
		}
		if m.State == "REBUILDING" {
			rebuilding++
		}
	}
	state := "HEALTHY"
	switch {
	case healthy == 0 && rebuilding == 0:
		state = "OFFLINE"
	case healthy == 0:
		state = "OFFLINE"
	case rebuilding > 0:
		state = "REBUILDING"
	case healthy < n:
		state = "DEGRADED"
	default:
		var pend int
		a.DB.QueryRow(`SELECT count(*) FROM file_copies fc JOIN files f ON f.id=fc.file_id WHERE f.set_id=? AND fc.state!='ok' AND f.deleted=0`, setID).Scan(&pend)
		if pend > 0 {
			state = "RESYNC"
		}
	}
	if state == old {
		return
	}
	a.DB.Exec(`UPDATE sets SET state=? WHERE set_id=?`, state, setID)
	a.setStateChanged(setID, profile, old, state, healthy, n)
}

func (a *App) setStateChanged(setID, profile, old, state string, healthy, n int) {
	key := "set.state." + setID
	var service int
	a.DB.QueryRow(`SELECT service_mode FROM sets WHERE set_id=?`, setID).Scan(&service)
	switch state {
	case "HEALTHY":
		a.ClearAlertsPrefix(key)
		if old != "" && old != "HEALTHY" {
			a.Alert("INFO", "set.healthy", setID, fmt.Sprintf("Set %s is HEALTHY again (%s).", setID, ProfileName(profile)), "", "")
		}
	case "OFFLINE":
		a.Alert("CRITICAL", "set.offline", setID, fmt.Sprintf("Set %s is OFFLINE: no healthy copy is reachable. Data in this set cannot be read right now.", setID), "Do not power off anything. Reinsert or reconnect the disks of this set (see Enclosure page). Data is still on the disks.", key)
	case "DEGRADED":
		lvl := "WARNING"
		msg := fmt.Sprintf("Set %s (%s) lost a copy: %d of %d disks healthy. Reads continue from the remaining disks.", setID, ProfileName(profile), healthy, n)
		todo := "Replace the failed disk (Disks page > Replace) or assign a spare. Rebuild starts automatically onto a spare if one is available."
		if healthy <= 1 {
			lvl = "CRITICAL"
			msg = fmt.Sprintf("Set %s (%s) is DEGRADED and has ONE good copy left. One more failure in this set loses data. Reads continue.", setID, ProfileName(profile))
		}
		if service == 1 {
			lvl = "INFO"
		}
		a.Alert(lvl, "set.degraded", setID, msg, todo, key)
	case "REBUILDING":
		a.ClearAlert(key)
		a.Alert("INFO", "rebuild.running", setID, fmt.Sprintf("Set %s is rebuilding onto a new disk. It is not safe against another failure until the rebuild finishes.", setID), "", "")
	}
}

// RecomputeAll refreshes every set.
func (a *App) RecomputeAll() {
	rows, _ := a.DB.Query(`SELECT set_id FROM sets`)
	if rows == nil {
		return
	}
	var ids []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		ids = append(ids, s)
	}
	rows.Close()
	for _, id := range ids {
		a.RecomputeSet(id)
	}
}

// CreateSet groups free disks into a new replica set.
func (a *App) CreateSet(profile string, diskIDs []string, label, user string) (*SetRec, error) {
	if a.IsStandby() {
		return nil, ErrStandby
	}
	n, ok := profileCopies[profile]
	if !ok {
		return nil, errors.New("profile must be P1 (1:1 mirror) or P2 (1:2 triple copy)")
	}
	if profile == "P0" && !a.DB.SettingBool("allow_p0") {
		return nil, errors.New("profile P0 (no protection) is disabled in settings")
	}
	if len(diskIDs) != n {
		return nil, fmt.Errorf("profile %s needs exactly %d disks, got %d", profile, n, len(diskIDs))
	}
	seen := map[string]bool{}
	var disks []*DiskRec
	for _, id := range diskIDs {
		if seen[id] {
			return nil, errors.New("the same disk was chosen twice")
		}
		seen[id] = true
		d, err := a.GetDisk(id)
		if err != nil {
			return nil, fmt.Errorf("unknown disk %s", id)
		}
		if d.Retired || d.Role != "free" || d.SetID != "" {
			return nil, fmt.Errorf("disk %s is not a free disk (role=%s)", id, d.Role)
		}
		if d.State != "ONLINE" {
			return nil, fmt.Errorf("disk %s is %s", id, d.State)
		}
		disks = append(disks, d)
	}
	sort.SliceStable(disks, func(i, j int) bool { return disks[i].Bay < disks[j].Bay })
	cnt := a.DB.MetaInt("set_counter") + 1
	a.DB.SetMeta("set_counter", fmt.Sprint(cnt))
	setID := fmt.Sprintf("P%02d", cnt)
	if _, err := a.DB.Exec(`INSERT INTO sets(set_id,profile,state,created,label) VALUES(?,?,?,?,?)`, setID, profile, "HEALTHY", now(), label); err != nil {
		return nil, err
	}
	var ids []string
	for _, d := range disks {
		ids = append(ids, d.DiskID)
	}
	for i, d := range disks {
		role := roleLetters[i]
		a.DB.Exec(`UPDATE disks SET set_id=?, role=? WHERE disk_id=?`, setID, role, d.DiskID)
		a.writeMembership(d.MountPath, d.DiskID, setID, role, profile, ids)
	}
	a.RecomputeSet(setID)
	a.Audit(user, "", "set.create", setID, "ok", profile+" disks="+strings.Join(ids, ","))
	defer a.RefreshStandalone(setID)
	a.Alert("INFO", "set.created", setID, fmt.Sprintf("Set %s created (%s) from disks %s.", setID, ProfileName(profile), strings.Join(ids, ", ")), "", "")
	return a.GetSet(setID)
}

func (a *App) writeMembership(root, diskID, setID, role, profile string, members []string) {
	m, err := ReadDiskMeta(root)
	if err != nil {
		return
	}
	m.SetID, m.Role, m.Profile, m.SetMembers = setID, role, profile, members
	m.OwnerNode, m.Epoch = a.Cfg.NodeID, a.Epoch()
	m.Generation++
	WriteDiskMeta(root, m)
}

// ProposeSets suggests sets from free disks, pairing across enclosure halves
// so one backplane fault cannot hit two disks of the same set.
func (a *App) ProposeSets(profile string) [][]string {
	n := profileCopies[profile]
	if n < 2 {
		return nil
	}
	var free []*DiskRec
	for _, d := range a.ListDisks(false) {
		if d.Role == "free" && d.SetID == "" && d.State == "ONLINE" {
			free = append(free, d)
		}
	}
	sort.SliceStable(free, func(i, j int) bool { return free[i].Bay < free[j].Bay })
	// split into n lanes by position so members come from different halves
	lane := make([][]*DiskRec, n)
	per := (len(free) + n - 1) / n
	for i, d := range free {
		l := i / maxInt(per, 1)
		if l >= n {
			l = n - 1
		}
		lane[l] = append(lane[l], d)
	}
	var out [][]string
	for i := 0; ; i++ {
		var set []string
		for l := 0; l < n; l++ {
			if i >= len(lane[l]) {
				set = nil
				break
			}
			set = append(set, lane[l][i].DiskID)
		}
		if set == nil {
			break
		}
		out = append(out, set)
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// MarkSpare turns a free disk into a hot spare, or back.
func (a *App) MarkSpare(diskID string, spare bool, user string) error {
	d, err := a.GetDisk(diskID)
	if err != nil {
		return err
	}
	if d.SetID != "" {
		return errors.New("disk belongs to a set")
	}
	role := "free"
	if spare {
		role = "spare"
	}
	a.DB.Exec(`UPDATE disks SET role=? WHERE disk_id=?`, role, diskID)
	if m, err := ReadDiskMeta(d.MountPath); err == nil {
		m.Role = role
		WriteDiskMeta(d.MountPath, m)
	}
	a.Audit(user, "", "disk.role", diskID, "ok", role)
	return nil
}

// SetServiceMode silences alerts for a set during planned work. The pull guard stays on.
func (a *App) SetServiceMode(setID string, on bool, user string) error {
	if _, err := a.GetSet(setID); err != nil {
		return err
	}
	a.DB.Exec(`UPDATE sets SET service_mode=? WHERE set_id=?`, b2i(on), setID)
	a.Audit(user, "", "set.service", setID, "ok", fmt.Sprint(on))
	return nil
}

// FreeSpaceReport summarises raw versus usable capacity per profile.
type CapacityRow struct {
	Profile     string `json:"profile"`
	Name        string `json:"name"`
	Sets        int    `json:"sets"`
	RawBytes    int64  `json:"raw_bytes"`
	UsableBytes int64  `json:"usable_bytes"`
	UsedBytes   int64  `json:"used_bytes"`
	FreeBytes   int64  `json:"free_bytes"`
}

func (a *App) Capacity() []CapacityRow {
	m := map[string]*CapacityRow{}
	for _, s := range a.ListSets() {
		r := m[s.Profile]
		if r == nil {
			r = &CapacityRow{Profile: s.Profile, Name: ProfileName(s.Profile)}
			m[s.Profile] = r
		}
		r.Sets++
		for _, d := range s.Members {
			r.RawBytes += d.SizeBytes
		}
		r.UsableBytes += s.SizeBytes
		r.UsedBytes += s.SizeBytes - s.FreeBytes
		r.FreeBytes += s.FreeBytes
	}
	var out []CapacityRow
	for _, p := range []string{"P1", "P2", "P0"} {
		if r, ok := m[p]; ok {
			out = append(out, *r)
		}
	}
	return out
}

func existsDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

var _ = filepath.Join

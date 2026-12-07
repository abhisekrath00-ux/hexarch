package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Audit appends a hash-chained record. Each record's hash covers the previous
// hash, so editing or deleting any row breaks the chain (see VerifyAudit).
func (a *App) Audit(user, ip, action, object, result, detail string) {
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	var prev string
	a.DB.QueryRow(`SELECT hash FROM audit ORDER BY id DESC LIMIT 1`).Scan(&prev)
	ts := time.Now().UnixMilli()
	h := auditHash(prev, ts, user, ip, action, object, result, detail)
	a.DB.Exec(`INSERT INTO audit(ts,user,ip,action,object,result,detail,prev_hash,hash) VALUES(?,?,?,?,?,?,?,?,?)`, ts, user, ip, action, object, result, detail, prev, h)
	// mirror to up to two online disks so the trail survives loss of the catalog
	line, _ := json.Marshal(map[string]any{"ts": ts, "user": user, "ip": ip, "action": action, "object": object, "result": result, "detail": detail, "prev": prev, "hash": h})
	n := 0
	for _, d := range a.ListDisks(false) {
		if n >= 2 {
			break
		}
		if d.State != "ONLINE" || d.Role == "spare" {
			continue
		}
		dir := filepath.Join(d.MountPath, "_ARCHIVE", "audit")
		if os.MkdirAll(dir, 0o755) != nil {
			continue
		}
		f, err := os.OpenFile(filepath.Join(dir, time.Now().UTC().Format("2006-01")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			continue
		}
		f.Write(append(line, '\n'))
		f.Close()
		n++
	}
}

func auditHash(prev string, ts int64, user, ip, action, object, result, detail string) string {
	s := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s|%s|%s|%s|%s|%s", prev, ts, user, ip, action, object, result, detail)))
	return hex.EncodeToString(s[:])
}

type AuditRec struct {
	ID     int64  `json:"id"`
	TS     int64  `json:"ts"`
	User   string `json:"user"`
	IP     string `json:"ip"`
	Action string `json:"action"`
	Object string `json:"object"`
	Result string `json:"result"`
	Detail string `json:"detail"`
	Hash   string `json:"hash"`
}

// VerifyAudit walks the chain. It returns the first broken record id (0 if intact) and the row count.
func (a *App) VerifyAudit() (brokenID int64, count int64, err error) {
	rows, err := a.DB.Query(`SELECT id,ts,user,ip,action,object,result,detail,prev_hash,hash FROM audit ORDER BY id`)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	prev := ""
	first := true
	for rows.Next() {
		var id, ts int64
		var u, ip, ac, ob, re, de, ph, h string
		rows.Scan(&id, &ts, &u, &ip, &ac, &ob, &re, &de, &ph, &h)
		count++
		if first {
			// the first surviving row may follow a pruned history; accept its prev as anchor
			prev = ph
			first = false
		}
		if ph != prev || auditHash(ph, ts, u, ip, ac, ob, re, de) != h {
			return id, count, nil
		}
		prev = h
	}
	return 0, count, nil
}

type AuditQuery struct {
	User, Action, Q string
	From, To        int64
	Limit, Offset   int
}

func (a *App) QueryAudit(q AuditQuery) ([]AuditRec, int) {
	where, args := "1=1", []any{}
	if q.User != "" {
		where += " AND user=?"
		args = append(args, q.User)
	}
	if q.Action != "" {
		where += " AND action LIKE ?"
		args = append(args, q.Action+"%")
	}
	if q.Q != "" {
		where += " AND (object LIKE ? OR detail LIKE ?)"
		args = append(args, "%"+q.Q+"%", "%"+q.Q+"%")
	}
	if q.From > 0 {
		where += " AND ts>=?"
		args = append(args, q.From*1000)
	}
	if q.To > 0 {
		where += " AND ts<=?"
		args = append(args, q.To*1000)
	}
	var total int
	a.DB.QueryRow("SELECT count(*) FROM audit WHERE "+where, args...).Scan(&total)
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 100
	}
	rows, err := a.DB.Query("SELECT id,ts,user,ip,action,object,result,detail,hash FROM audit WHERE "+where+" ORDER BY id DESC LIMIT ? OFFSET ?", append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0
	}
	defer rows.Close()
	var out []AuditRec
	for rows.Next() {
		var r AuditRec
		rows.Scan(&r.ID, &r.TS, &r.User, &r.IP, &r.Action, &r.Object, &r.Result, &r.Detail, &r.Hash)
		out = append(out, r)
	}
	return out, total
}

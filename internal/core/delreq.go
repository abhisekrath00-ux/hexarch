package core

import (
	"errors"
	"fmt"
	"strings"
)

// Deletion needs three steps and is logged at every step:
//  1. REQUEST  - a user with write access gives a reason (min 10 characters).
//  2. APPROVE  - a user holding files.delete (the super admin) re-enters their
//     password and adds a note. When two or more users hold files.delete, the
//     approver must be a different person than the requester.
//  3. EXECUTE  - a files.delete holder re-enters their password and types the
//     exact phrase "DELETE <file name>". The file moves to the recycle bin on
//     every copy. Permanent removal is a separate gated step (PurgeGated).
// A request expires if not executed within delete_approval_hours of approval.

type DeleteRequest struct {
	ID          int64  `json:"id"`
	FileID      string `json:"file_id"`
	Name        string `json:"name"`
	Project     string `json:"project"`
	RequestedBy string `json:"requested_by"`
	Reason      string `json:"reason"`
	RequestedAt int64  `json:"requested_at"`
	State       string `json:"state"` // pending approved executed rejected canceled expired
	ApprovedBy  string `json:"approved_by"`
	ApproveNote string `json:"approve_note"`
	ApprovedAt  int64  `json:"approved_at"`
	ExecutedBy  string `json:"executed_by"`
	ExecutedAt  int64  `json:"executed_at"`
	ClosedBy    string `json:"closed_by"`
	ClosedNote  string `json:"closed_note"`
	Phrase      string `json:"confirm_phrase"`
}

const delCols = `id,file_id,name,project,requested_by,reason,requested_at,state,approved_by,approve_note,approved_at,executed_by,executed_at,closed_by,closed_note`

func scanDel(sc interface{ Scan(...any) error }) (*DeleteRequest, error) {
	var r DeleteRequest
	err := sc.Scan(&r.ID, &r.FileID, &r.Name, &r.Project, &r.RequestedBy, &r.Reason, &r.RequestedAt, &r.State, &r.ApprovedBy, &r.ApproveNote, &r.ApprovedAt, &r.ExecutedBy, &r.ExecutedAt, &r.ClosedBy, &r.ClosedNote)
	r.Phrase = "DELETE " + r.Name
	return &r, err
}

// VerifyPassword re-checks a user's password for a sensitive step. Failures count
// toward the normal account lockout and are audited.
func (a *App) VerifyPassword(name, pw, ip string) error {
	var id int64
	var hash string
	var failed int
	var locked int64
	if err := a.DB.QueryRow(`SELECT id,pass_hash,failed,locked_until FROM users WHERE name=? AND disabled=0`, name).Scan(&id, &hash, &failed, &locked); err != nil {
		return ErrAuth
	}
	if locked > now() {
		return errors.New("account locked, try again later")
	}
	if !checkPassword(hash, pw) {
		failed++
		lock := int64(0)
		if failed >= a.DB.SettingInt("lockout_failures") {
			lock = now() + int64(a.DB.SettingInt("lockout_minutes"))*60
			failed = 0
		}
		a.DB.Exec(`UPDATE users SET failed=?, locked_until=? WHERE id=?`, failed, lock, id)
		a.Audit(name, ip, "delete.reauth", name, "fail", "bad password at a deletion step")
		return errors.New("password is wrong")
	}
	return nil
}

func (a *App) deleteCapableUsers() int {
	n := 0
	for _, u := range a.ListUsers() {
		if !u.Disabled && a.Has(u, "files.delete") {
			n++
		}
	}
	return n
}

// TwoPersonRule reports whether approvals must come from someone other than the requester.
func (a *App) TwoPersonRule() bool { return a.deleteCapableUsers() >= 2 }

func (a *App) expireDeleteRequests() {
	h := int64(a.DB.SettingInt("delete_approval_hours"))
	if h <= 0 {
		h = 24
	}
	a.DB.Exec(`UPDATE delete_requests SET state='expired' WHERE state='approved' AND approved_at<?`, now()-h*3600)
	a.DB.Exec(`UPDATE delete_requests SET state='expired' WHERE state='pending' AND requested_at<?`, now()-7*86400)
}

func (a *App) GetDeleteRequest(id int64) (*DeleteRequest, error) {
	a.expireDeleteRequests()
	r, err := scanDel(a.DB.QueryRow(`SELECT `+delCols+` FROM delete_requests WHERE id=?`, id))
	if err != nil {
		return nil, errors.New("no such deletion request")
	}
	return r, nil
}

// ListDeleteRequests lists requests; mine limits to those the user created.
func (a *App) ListDeleteRequests(state, mine string, limit int) []*DeleteRequest {
	a.expireDeleteRequests()
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT ` + delCols + ` FROM delete_requests WHERE 1=1`
	var args []any
	if state != "" {
		q += ` AND state=?`
		args = append(args, state)
	}
	if mine != "" {
		q += ` AND requested_by=?`
		args = append(args, mine)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := a.DB.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*DeleteRequest
	for rows.Next() {
		if r, err := scanDel(rows); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// RequestDelete is step 1.
func (a *App) RequestDelete(fileID, user, ip, reason string) (*DeleteRequest, error) {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) < 10 {
		return nil, errors.New("give a reason of at least 10 characters")
	}
	f, err := a.GetFile(fileID)
	if err != nil {
		return nil, err
	}
	if f.Deleted {
		return nil, errors.New("this file is already in the recycle bin")
	}
	a.expireDeleteRequests()
	var open int
	a.DB.QueryRow(`SELECT count(*) FROM delete_requests WHERE file_id=? AND state IN ('pending','approved')`, f.ID).Scan(&open)
	if open > 0 {
		return nil, errors.New("a deletion request for this file is already open")
	}
	res, err := a.DB.Exec(`INSERT INTO delete_requests(file_id,name,project,requested_by,reason,requested_at,state) VALUES(?,?,?,?,?,?,'pending')`, f.ID, f.Name, f.Project, user, reason, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	a.Audit(user, ip, "delete.request", f.ID, "ok", fmt.Sprintf("request %d: %s: %s", id, f.Name, reason))
	a.Emit("delete.requested", map[string]any{"request": id, "file": f.ID, "name": f.Name, "by": user})
	return a.GetDeleteRequest(id)
}

// ApproveDelete is step 2.
func (a *App) ApproveDelete(id int64, approver, ip, password, note string) (*DeleteRequest, error) {
	r, err := a.GetDeleteRequest(id)
	if err != nil {
		return nil, err
	}
	if r.State != "pending" {
		return nil, fmt.Errorf("request is %s, not pending", r.State)
	}
	if strings.TrimSpace(note) == "" {
		return nil, errors.New("add an approval note")
	}
	if a.TwoPersonRule() && approver == r.RequestedBy {
		a.Audit(approver, ip, "delete.approve", r.FileID, "refused", fmt.Sprintf("request %d: requester cannot approve own request", id))
		return nil, errors.New("not allowed: the requester cannot approve their own request while another super admin exists")
	}
	if err := a.VerifyPassword(approver, password, ip); err != nil {
		return nil, err
	}
	a.DB.Exec(`UPDATE delete_requests SET state='approved', approved_by=?, approve_note=?, approved_at=? WHERE id=? AND state='pending'`, approver, note, now(), id)
	a.Audit(approver, ip, "delete.approve", r.FileID, "ok", fmt.Sprintf("request %d: %s: %s", id, r.Name, note))
	return a.GetDeleteRequest(id)
}

// ExecuteDelete is step 3. confirm must equal "DELETE <file name>".
func (a *App) ExecuteDelete(id int64, user, ip, password, confirm string) (*DeleteRequest, error) {
	r, err := a.GetDeleteRequest(id)
	if err != nil {
		return nil, err
	}
	if r.State != "approved" {
		return nil, fmt.Errorf("request is %s, not approved", r.State)
	}
	if strings.TrimSpace(confirm) != r.Phrase {
		a.Audit(user, ip, "delete.execute", r.FileID, "refused", fmt.Sprintf("request %d: confirmation phrase did not match", id))
		return nil, fmt.Errorf("type exactly: %s", r.Phrase)
	}
	if err := a.VerifyPassword(user, password, ip); err != nil {
		return nil, err
	}
	if err := a.DeleteFile(r.FileID, user); err != nil {
		a.Audit(user, ip, "delete.execute", r.FileID, "fail", fmt.Sprintf("request %d: %v", id, err))
		return nil, err
	}
	a.DB.Exec(`UPDATE delete_requests SET state='executed', executed_by=?, executed_at=? WHERE id=?`, user, now(), id)
	a.Audit(user, ip, "delete.execute", r.FileID, "ok", fmt.Sprintf("request %d: %s moved to recycle bin (requested by %s, approved by %s)", id, r.Name, r.RequestedBy, r.ApprovedBy))
	return a.GetDeleteRequest(id)
}

// CloseDelete rejects (by an approver) or cancels (by the requester or an approver) an open request.
func (a *App) CloseDelete(id int64, user, ip, note string, canApprove bool) (*DeleteRequest, error) {
	r, err := a.GetDeleteRequest(id)
	if err != nil {
		return nil, err
	}
	if r.State != "pending" && r.State != "approved" {
		return nil, fmt.Errorf("request is already %s", r.State)
	}
	if !canApprove && user != r.RequestedBy {
		return nil, errors.New("not allowed: only the requester or a super admin can close this request")
	}
	st := "canceled"
	if canApprove && user != r.RequestedBy {
		st = "rejected"
	}
	a.DB.Exec(`UPDATE delete_requests SET state=?, closed_by=?, closed_note=? WHERE id=?`, st, user, note, id)
	a.Audit(user, ip, "delete."+strings.TrimSuffix(st, "ed"), r.FileID, "ok", fmt.Sprintf("request %d: %s", id, note))
	return a.GetDeleteRequest(id)
}

// PurgeGated permanently removes everything in the recycle bin. It needs files.delete,
// the user's password and the typed phrase "PURGE <n> FILES".
func (a *App) PurgeGated(user, ip, password, confirm string) (int, error) {
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE deleted=1`).Scan(&n)
	want := fmt.Sprintf("PURGE %d FILES", n)
	if strings.TrimSpace(confirm) != want {
		a.Audit(user, ip, "trash.purge", "", "refused", "confirmation phrase did not match")
		return 0, fmt.Errorf("type exactly: %s", want)
	}
	if err := a.VerifyPassword(user, password, ip); err != nil {
		return 0, err
	}
	a.Audit(user, ip, "trash.purge", "", "start", fmt.Sprintf("%d files will be permanently removed", n))
	return a.PurgeTrash(true, user), nil
}

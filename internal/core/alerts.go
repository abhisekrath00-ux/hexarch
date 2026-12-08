package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"
)

// Notifier delivers an alert to the outside world. Tests replace it.
type Notifier interface {
	Notify(al AlertRec, repeat bool)
}

type AlertRec struct {
	ID          int64  `json:"id"`
	TS          int64  `json:"ts"`
	Level       string `json:"level"` // CRITICAL WARNING INFO
	Kind        string `json:"kind"`
	Subject     string `json:"subject"`
	Message     string `json:"message"`
	WhatToDo    string `json:"what_to_do"`
	State       string `json:"state"` // open ack cleared
	AckBy       string `json:"ack_by"`
	AckAt       int64  `json:"ack_at"`
	Note        string `json:"note"`
	NotifyCount int64  `json:"notify_count"`
	Dedupe      string `json:"dedupe"`
	ClearedAt   int64  `json:"cleared_at"`
	Escalated   bool   `json:"escalated"`
}

const alertCols = `id,ts,level,kind,subject,message,what_to_do,state,ack_by,ack_at,note,notify_count,dedupe,cleared_at,escalated`

func scanAlert(sc interface{ Scan(...any) error }) (AlertRec, error) {
	var r AlertRec
	var esc int
	err := sc.Scan(&r.ID, &r.TS, &r.Level, &r.Kind, &r.Subject, &r.Message, &r.WhatToDo, &r.State, &r.AckBy, &r.AckAt, &r.Note, &r.NotifyCount, &r.Dedupe, &r.ClearedAt, &esc)
	r.Escalated = esc == 1
	return r, err
}

// Alert raises an alert. When dedupe is non-empty and an open or acknowledged
// alert with the same key exists, the existing alert is refreshed instead of
// creating (and notifying) a duplicate.
func (a *App) Alert(level, kind, subject, message, whatToDo, dedupe string) int64 {
	a.alertMu.Lock()
	defer a.alertMu.Unlock()
	if dedupe != "" {
		var id int64
		err := a.DB.QueryRow(`SELECT id FROM alerts WHERE dedupe=? AND state IN ('open','ack') ORDER BY id DESC LIMIT 1`, dedupe).Scan(&id)
		if err == nil {
			a.DB.Exec(`UPDATE alerts SET message=?, level=? WHERE id=?`, message, level, id)
			return id
		}
	}
	res, err := a.DB.Exec(`INSERT INTO alerts(ts,level,kind,subject,message,what_to_do,state,dedupe,last_notified,notify_count) VALUES(?,?,?,?,?,?, 'open',?,?,1)`,
		now(), level, kind, subject, message, whatToDo, dedupe, now())
	if err != nil {
		if a.DB.Replica || a.ReprobeReplica() {
			a.alertEphemeral(level, kind, subject, message, whatToDo, dedupe)
		}
		return 0
	}
	id, _ := res.LastInsertId()
	if level == "INFO" {
		// info alerts are history only, they do not need acknowledging
		a.DB.Exec(`UPDATE alerts SET state='cleared', cleared_at=? WHERE id=?`, now(), id)
	}
	if rec, err := scanAlert(a.DB.QueryRow(`SELECT `+alertCols+` FROM alerts WHERE id=?`, id)); err == nil {
		a.Log.Printf("ALERT %s %s: %s", level, kind, message)
		n := a.Notifier
		a.Go(func(ctx context.Context) { n.Notify(rec, false) })
	}
	return id
}

// alertEphemeral handles an alert that cannot persist because the catalog is a
// read-only replica. A standby is exactly the node that must raise ha.peer.down
// when the active server dies, so the alert still logs and notifies, deduped in
// memory on the repeat window. Caller holds alertMu.
func (a *App) alertEphemeral(level, kind, subject, message, whatToDo, dedupe string) {
	repeat := int64(a.DB.SettingInt("alert_repeat_minutes")) * 60
	if repeat <= 0 {
		repeat = 900
	}
	if dedupe != "" {
		if now()-a.memAlertNotify[dedupe] < repeat {
			return
		}
		a.memAlertNotify[dedupe] = now()
	}
	a.Log.Printf("ALERT %s %s: %s", level, kind, message)
	rec := AlertRec{TS: now(), Level: level, Kind: kind, Subject: subject, Message: message, WhatToDo: whatToDo, State: "open", Dedupe: dedupe, NotifyCount: 1}
	n := a.Notifier
	a.Go(func(ctx context.Context) { n.Notify(rec, false) })
}

// ClearAlert auto-clears alerts with the dedupe key (condition no longer true).
func (a *App) ClearAlert(dedupe string) {
	a.DB.Exec(`UPDATE alerts SET state='cleared', cleared_at=? WHERE dedupe=? AND state IN ('open','ack')`, now(), dedupe)
}

func (a *App) ClearAlertsPrefix(prefix string) {
	a.DB.Exec(`UPDATE alerts SET state='cleared', cleared_at=? WHERE dedupe LIKE ? AND state IN ('open','ack')`, now(), prefix+"%")
}

func (a *App) AckAlert(id int64, user, note string) error {
	res, err := a.DB.Exec(`UPDATE alerts SET state='ack', ack_by=?, ack_at=?, note=? WHERE id=? AND state='open'`, user, now(), note, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("alert %d is not open", id)
	}
	a.Audit(user, "", "alert.ack", fmt.Sprint(id), "ok", note)
	return nil
}

func (a *App) ListAlerts(state string, limit int) []AlertRec {
	q := `SELECT ` + alertCols + ` FROM alerts`
	var args []any
	switch state {
	case "active":
		q += ` WHERE state IN ('open','ack')`
	case "open", "ack", "cleared":
		q += ` WHERE state=?`
		args = append(args, state)
	}
	q += ` ORDER BY CASE level WHEN 'CRITICAL' THEN 0 WHEN 'WARNING' THEN 1 ELSE 2 END, id DESC LIMIT ?`
	if limit <= 0 {
		limit = 200
	}
	args = append(args, limit)
	rows, err := a.DB.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []AlertRec
	for rows.Next() {
		if r, err := scanAlert(rows); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// alertLoop repeats critical alerts until acknowledged and escalates.
func (a *App) alertLoop(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.repeatAlerts()
		}
	}
}

func (a *App) repeatAlerts() {
	rep := int64(a.DB.SettingInt("alert_repeat_minutes")) * 60
	esc := int64(a.DB.SettingInt("alert_escalate_minutes")) * 60
	rows, err := a.DB.Query(`SELECT ` + alertCols + `, last_notified FROM alerts WHERE state='open' AND level='CRITICAL'`)
	if err != nil {
		return
	}
	type item struct {
		rec  AlertRec
		last int64
	}
	var items []item
	for rows.Next() {
		var r AlertRec
		var esc int
		var last int64
		if err := rows.Scan(&r.ID, &r.TS, &r.Level, &r.Kind, &r.Subject, &r.Message, &r.WhatToDo, &r.State, &r.AckBy, &r.AckAt, &r.Note, &r.NotifyCount, &r.Dedupe, &r.ClearedAt, &esc, &last); err == nil {
			r.Escalated = esc == 1
			items = append(items, item{r, last})
		}
	}
	rows.Close()
	for _, it := range items {
		if rep > 0 && now()-it.last >= rep {
			a.DB.Exec(`UPDATE alerts SET last_notified=?, notify_count=notify_count+1 WHERE id=?`, now(), it.rec.ID)
			it.rec.Message = "[REMINDER] " + it.rec.Message
			a.Notifier.Notify(it.rec, true)
		}
		if esc > 0 && !it.rec.Escalated && now()-it.rec.TS >= esc {
			a.DB.Exec(`UPDATE alerts SET escalated=1 WHERE id=?`, it.rec.ID)
			it.rec.Escalated = true
			it.rec.Message = "[ESCALATED - not acknowledged for over an hour] " + it.rec.Message
			a.Notifier.Notify(it.rec, true)
		}
	}
}

// ---------------------------------------------------------------- default channels

type defaultNotifier struct{ app *App }

func (n *defaultNotifier) Notify(al AlertRec, repeat bool) {
	a := n.app
	text := fmt.Sprintf("[%s] %s\n%s\n\nWhat to do: %s\nTime: %s\n", al.Level, al.Subject, al.Message, al.WhatToDo, time.Unix(al.TS, 0).Format(time.RFC1123))
	if al.Level == "INFO" {
		return
	}
	if host := a.DB.Setting("smtp_host"); host != "" && a.DB.Setting("smtp_to") != "" {
		to := splitList(a.DB.Setting("smtp_to"))
		if al.Escalated {
			to = append(to, splitList(a.DB.Setting("smtp_to_escalation"))...)
		}
		if err := sendMail(host, a.DB.Setting("smtp_port"), a.DB.Setting("smtp_from"), to, fmt.Sprintf("[HexArch %s] %s", al.Level, al.Subject), text); err != nil {
			a.Log.Printf("smtp: %v", err)
		}
	}
	if addr := a.DB.Setting("syslog_addr"); addr != "" {
		sev := 4
		if al.Level == "CRITICAL" {
			sev = 2
		}
		msg := fmt.Sprintf("<%d>%s hexarch: %s %s - %s", 16*8+sev, time.Now().Format(time.Stamp), al.Level, al.Subject, oneLine(al.Message))
		if c, err := net.DialTimeout("udp", addr, 3*time.Second); err == nil {
			c.Write([]byte(msg))
			c.Close()
		}
	}
	if addr := a.DB.Setting("snmp_trap_addr"); addr != "" {
		sendSNMPTrap(addr, a.DB.Setting("snmp_community"), al.Level+": "+al.Subject+" - "+oneLine(al.Message))
	}
	a.Emit("alert", map[string]any{"level": al.Level, "kind": al.Kind, "subject": al.Subject, "message": al.Message, "what_to_do": al.WhatToDo})
	if u := a.DB.Setting("webhook_url"); u != "" {
		body := fmt.Sprintf(`{"level":%q,"subject":%q,"message":%q,"what_to_do":%q,"ts":%d}`, al.Level, al.Subject, al.Message, al.WhatToDo, al.TS)
		cl := http.Client{Timeout: 5 * time.Second}
		if resp, err := cl.Post(u, "application/json", strings.NewReader(body)); err == nil {
			resp.Body.Close()
		}
	}
	if cmd := a.DB.Setting("sms_command"); cmd != "" && al.Level == "CRITICAL" {
		c := hookCommand(cmd)
		c.Env = append(c.Environ(), "HEXARCH_ALERT="+oneLine(al.Subject+": "+al.Message))
		c.Run()
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func sendMail(host, port, from string, to []string, subject, body string) error {
	if len(to) == 0 {
		return nil
	}
	msg := "From: " + from + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + subject + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body
	return smtp.SendMail(net.JoinHostPort(host, port), nil, from, to, []byte(msg))
}

// ------- minimal SNMP v2c trap encoder (BER)

func berLen(n int) []byte {
	if n < 128 {
		return []byte{byte(n)}
	}
	var b []byte
	for x := n; x > 0; x >>= 8 {
		b = append([]byte{byte(x)}, b...)
	}
	return append([]byte{0x80 | byte(len(b))}, b...)
}
func ber(tag byte, content []byte) []byte {
	return append(append([]byte{tag}, berLen(len(content))...), content...)
}
func berInt(v int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(v))
	i := 0
	for i < 7 && ((b[i] == 0 && b[i+1]&0x80 == 0) || (b[i] == 0xff && b[i+1]&0x80 != 0)) {
		i++
	}
	return ber(0x02, b[i:])
}
func berOID(oid []int) []byte {
	b := []byte{byte(oid[0]*40 + oid[1])}
	for _, n := range oid[2:] {
		var enc []byte
		enc = append(enc, byte(n&0x7f))
		for n >>= 7; n > 0; n >>= 7 {
			enc = append([]byte{byte(n&0x7f) | 0x80}, enc...)
		}
		b = append(b, enc...)
	}
	return ber(0x06, b)
}

// BuildSNMPTrap builds an SNMPv2c trap PDU. OID 1.3.6.1.4.1.99999 is a private placeholder enterprise arc.
func BuildSNMPTrap(community, msg string) []byte {
	sysUp := ber(0x30, append(berOID([]int{1, 3, 6, 1, 2, 1, 1, 3, 0}), ber(0x43, berInt(int64(time.Now().Unix() % 1000000))[2:])...))
	trapOID := ber(0x30, append(berOID([]int{1, 3, 6, 1, 6, 3, 1, 1, 4, 1, 0}), berOID([]int{1, 3, 6, 1, 4, 1, 99999, 1, 1})...))
	text := ber(0x30, append(berOID([]int{1, 3, 6, 1, 4, 1, 99999, 1, 2}), ber(0x04, []byte(msg))...))
	vbs := ber(0x30, bytes.Join([][]byte{sysUp, trapOID, text}, nil))
	pdu := ber(0xa7, bytes.Join([][]byte{berInt(time.Now().Unix() & 0x7fffffff), berInt(0), berInt(0), vbs}, nil))
	return ber(0x30, bytes.Join([][]byte{berInt(1), ber(0x04, []byte(community)), pdu}, nil))
}

func sendSNMPTrap(addr, community, msg string) {
	if !strings.Contains(addr, ":") {
		addr += ":162"
	}
	c, err := net.DialTimeout("udp", addr, 3*time.Second)
	if err != nil {
		return
	}
	defer c.Close()
	c.Write(BuildSNMPTrap(community, msg))
}

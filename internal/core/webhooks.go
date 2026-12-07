package core

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// EventNames lists what a webhook can subscribe to.
var EventNames = []string{"alert", "file.stored", "job.done", "job.failed", "disk.state", "test"}

type Webhook struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Events     string `json:"events"`
	Enabled    bool   `json:"enabled"`
	Created    int64  `json:"created"`
	LastAt     int64  `json:"last_at"`
	LastStatus string `json:"last_status"`
	Failures   int    `json:"failures"`
}

func (a *App) ListWebhooks() []Webhook {
	rows, err := a.DB.Query(`SELECT id,name,url,events,enabled,created,last_at,last_status,failures FROM webhooks ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		var w Webhook
		var en int
		rows.Scan(&w.ID, &w.Name, &w.URL, &w.Events, &en, &w.Created, &w.LastAt, &w.LastStatus, &w.Failures)
		w.Enabled = en == 1
		out = append(out, w)
	}
	return out
}

func (a *App) CreateWebhook(name, raw, events string) (secret string, id int64, err error) {
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", 0, errors.New("url must be http or https")
	}
	if strings.TrimSpace(name) == "" {
		return "", 0, errors.New("a name is required")
	}
	if events == "" {
		events = "*"
	}
	for _, ev := range splitList(events) {
		if ev == "*" {
			continue
		}
		ok := false
		for _, n := range EventNames {
			ok = ok || n == ev
		}
		if !ok {
			return "", 0, fmt.Errorf("unknown event %q", ev)
		}
	}
	secret = randToken()
	res, e := a.DB.Exec(`INSERT INTO webhooks(name,url,secret,events,created) VALUES(?,?,?,?,?)`, name, raw, secret, events, now())
	if e != nil {
		return "", 0, e
	}
	id, _ = res.LastInsertId()
	return secret, id, nil
}

// Emit sends an event to every matching webhook. It never blocks the caller.
func (a *App) Emit(event string, data any) {
	rows, err := a.DB.Query(`SELECT id,events FROM webhooks WHERE enabled=1`)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var ev string
		rows.Scan(&id, &ev)
		for _, e := range splitList(ev) {
			if e == "*" || e == event {
				ids = append(ids, id)
				break
			}
		}
	}
	rows.Close()
	for _, id := range ids {
		go a.deliver(id, event, data)
	}
}

func (a *App) deliver(id int64, event string, data any) string {
	var u, secret string
	if a.DB.QueryRow(`SELECT url,secret FROM webhooks WHERE id=?`, id).Scan(&u, &secret) != nil {
		return "gone"
	}
	body, _ := json.Marshal(map[string]any{"event": event, "ts": time.Now().Unix(), "host": a.DB.Setting("org_name"), "data": data})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	status := ""
	for try := 0; try < 3; try++ {
		req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-HexArch-Event", event)
		req.Header.Set("X-HexArch-Signature", sig)
		cl := http.Client{Timeout: 5 * time.Second}
		resp, err := cl.Do(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode < 300 {
				a.DB.Exec(`UPDATE webhooks SET last_at=?, last_status=?, failures=0 WHERE id=?`, now(), "ok", id)
				return "ok"
			}
			status = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else {
			status = err.Error()
		}
		time.Sleep(time.Duration(1<<try) * time.Second)
	}
	a.DB.Exec(`UPDATE webhooks SET last_at=?, last_status=?, failures=failures+1 WHERE id=?`, now(), status, id)
	return status
}

func (a *App) TestWebhook(id int64) map[string]any {
	var u, secret string
	if a.DB.QueryRow(`SELECT url,secret FROM webhooks WHERE id=?`, id).Scan(&u, &secret) != nil {
		return map[string]any{"result": "not found"}
	}
	return map[string]any{"result": a.deliver(id, "test", map[string]string{"message": "HexArch webhook test"})}
}

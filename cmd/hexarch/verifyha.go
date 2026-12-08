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
	"strings"
	"time"
)

type haNode struct {
	name, base, tok string
}

// runVerifyHA checks a two-node install and, with -switchover, performs a planned
// switchover and back. One line per check, a final count and a hash of the report.
func runVerifyHA(args []string) {
	fs := flag.NewFlagSet("verify-ha", flag.ExitOnError)
	aURL := fs.String("a", "", "address of node A, for example https://10.0.0.11:8443")
	bURL := fs.String("b", "", "address of node B")
	vip := fs.String("vip", "", "service address (VIP) URL, for example https://10.0.0.10:8443 (optional)")
	user := fs.String("user", os.Getenv("HEXARCH_VERIFY_USER"), "administrator name (same on both nodes)")
	passEnv := fs.String("pass-env", "HEXARCH_VERIFY_PASS", "environment variable with the administrator password")
	switchover := fs.Bool("switchover", false, "also run a planned switchover to the standby and back (writes test files, moves the disks)")
	out := fs.String("out", "hexarch-ha-report.txt", "report file")
	fs.Parse(args)
	if *aURL == "" || *bURL == "" {
		fmt.Println("usage: hexarch verify-ha -a URL -b URL [-vip URL] -user NAME [-switchover]")
		os.Exit(2)
	}
	pass := os.Getenv(*passEnv)
	var lines []string
	p, f, s := 0, 0, 0
	rec := func(res, id, name, detail string) {
		switch res {
		case "PASS":
			p++
		case "FAIL":
			f++
		case "SKIP":
			s++
		}
		l := fmt.Sprintf("[%s] %s %s", res, id, name)
		if detail != "" {
			l += " | " + detail
		}
		lines = append(lines, l)
		fmt.Println(l)
	}
	chk := func(id, name string, err error, detail string) bool {
		if err != nil {
			rec("FAIL", id, name, err.Error())
			return false
		}
		rec("PASS", id, name, detail)
		return true
	}
	cl := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
	call := func(n *haNode, method, path string, body []byte, ct string) (int, []byte, error) {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, _ := http.NewRequest(method, strings.TrimRight(n.base, "/")+"/api/v1"+path, rd)
		if n.tok != "" {
			req.Header.Set("Authorization", "Bearer "+n.tok)
		}
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		r, err := cl.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b, nil
	}
	login := func(n *haNode) error {
		lb, _ := json.Marshal(map[string]string{"name": *user, "password": pass})
		c, b, err := call(n, "POST", "/auth/login", lb, "application/json")
		if err != nil {
			return err
		}
		var lr struct{ Token string }
		json.Unmarshal(b, &lr)
		if c != 200 || lr.Token == "" {
			return fmt.Errorf("sign-in refused on %s (status %d)", n.name, c)
		}
		n.tok = lr.Token
		return nil
	}
	type haSt struct {
		Mode, Node, Message string
		Epoch               int64
		Frozen              string `json:"writes_frozen"`
		FenceSet            bool   `json:"fence_command_set"`
	}
	status := func(n *haNode) (haSt, error) {
		var st haSt
		c, b, err := call(n, "GET", "/ha", nil, "")
		if err != nil {
			return st, err
		}
		if c != 200 {
			return st, fmt.Errorf("status %d", c)
		}
		return st, json.Unmarshal(b, &st)
	}
	upload := func(n *haNode, name string, data []byte) (string, error) {
		q := url.Values{"project": {"VerifyHA"}, "name": {name}}
		c, b, err := call(n, "POST", "/files?"+q.Encode(), data, "application/octet-stream")
		if err != nil {
			return "", err
		}
		if c != 200 && c != 201 {
			return "", fmt.Errorf("status %d: %.160s", c, b)
		}
		var fr struct{ ID, Sha256 string }
		json.Unmarshal(b, &fr)
		h := sha256.Sum256(data)
		if fr.Sha256 != hex.EncodeToString(h[:]) {
			return fr.ID, fmt.Errorf("hash mismatch")
		}
		return fr.ID, nil
	}
	download := func(n *haNode, id string) ([]byte, error) {
		c, b, err := call(n, "GET", "/files/"+id+"/download", nil, "")
		if err == nil && c != 200 {
			err = fmt.Errorf("status %d", c)
		}
		return b, err
	}
	A := &haNode{"A", *aURL, ""}
	B := &haNode{"B", *bURL, ""}
	V := &haNode{"VIP", *vip, ""}

	for _, n := range []*haNode{A, B} {
		c, b, err := call(n, "GET", "/health", nil, "")
		if err == nil && c != 200 {
			err = fmt.Errorf("status %d", c)
		}
		chk("H01-"+n.name, "node "+n.name+" answers /health", err, string(bytes.TrimSpace(b)))
	}
	if pass == "" || *user == "" {
		rec("SKIP", "H02", "signed-in checks", "set -user and the password variable "+*passEnv)
		finishReport(*out, lines, p, f, s)
		return
	}
	e1, e2 := login(A), login(B)
	chk("H02-A", "administrator can sign in on A", e1, "")
	chk("H02-B", "administrator can sign in on B", e2, "")
	if e1 != nil || e2 != nil {
		finishReport(*out, lines, p, f, s)
		return
	}
	sa, ea := status(A)
	sb, eb := status(B)
	chk("H03", "both nodes report their HA state", firstErr(ea, eb), fmt.Sprintf("A=%s/%s epoch %d, B=%s/%s epoch %d", sa.Node, sa.Mode, sa.Epoch, sb.Node, sb.Mode, sb.Epoch))
	var act, stb *haNode
	var as, ss haSt
	var err error
	switch {
	case sa.Mode == "active" && sb.Mode != "active":
		act, stb, as, ss = A, B, sa, sb
	case sb.Mode == "active" && sa.Mode != "active":
		act, stb, as, ss = B, A, sb, sa
	default:
		err = fmt.Errorf("A is %q and B is %q: exactly one node must be active", sa.Mode, sb.Mode)
	}
	chk("H04", "exactly one node is active (no split brain)", err, "")
	if act == nil {
		finishReport(*out, lines, p, f, s)
		return
	}
	rec("INFO", "H04i", "roles", fmt.Sprintf("active=%s (%s) standby=%s (%s, %s)", act.name, as.Node, stb.name, ss.Node, ss.Mode))
	var e error
	if as.Frozen != "" {
		e = fmt.Errorf("active node has writes frozen: %s", as.Frozen)
	}
	chk("H05", "active node accepts writes (not frozen)", e, "")
	e = nil
	if !ss.FenceSet {
		e = fmt.Errorf("standby has no fence command: automatic failover will refuse to act (set ha_fence_command, or keep manual takeover)")
	}
	if e != nil {
		rec("INFO", "H06", "standby fence command", e.Error())
	} else {
		rec("PASS", "H06", "standby has a fence command", "")
	}
	// the standby must refuse writes
	_, e = upload(stb, "must-fail.txt", []byte("x"))
	if e == nil {
		e = fmt.Errorf("the standby accepted a write: both nodes could write to the disks")
	} else {
		e = nil
	}
	chk("H07", "standby refuses writes", e, "")
	// VIP
	if *vip == "" {
		rec("SKIP", "H08", "VIP checks", "no -vip given")
	} else {
		V.tok = ""
		c, b, err := call(V, "GET", "/health", nil, "")
		if err == nil && c != 200 {
			err = fmt.Errorf("status %d", c)
		}
		chk("H08", "VIP answers", err, string(bytes.TrimSpace(b)))
		if err == nil {
			e1 := login(V)
			vs, e2 := status(V)
			if e := firstErr(e1, e2); e == nil && vs.Node != as.Node {
				e1 = fmt.Errorf("VIP reaches node %q, the active node is %q", vs.Node, as.Node)
			} else {
				e1 = e
			}
			chk("H09", "VIP is held by the active node", e1, "")
		}
	}
	// replicated read/write through the active node (via VIP when given)
	front := act
	if *vip != "" && V.tok != "" {
		front = V
	}
	data := make([]byte, 2<<20)
	rand.Read(data)
	id, e := upload(front, "ha-before-"+fmt.Sprint(time.Now().Unix())+".bin", data)
	chk("H10", "upload 2 MB through the "+front.name+" address", e, id)

	if !*switchover {
		rec("SKIP", "H11", "planned switchover and back", "run again with -switchover (moves the disks; do it in a quiet period)")
		finishReport(*out, lines, p, f, s)
		return
	}
	// planned switchover act -> stb
	c, b, e := call(act, "POST", "/ha/release", nil, "")
	if e == nil && c != 200 && c != 204 {
		e = fmt.Errorf("status %d: %.200s", c, b)
	}
	chk("H11", "planned release on the active node", e, "")
	if e != nil {
		finishReport(*out, lines, p, f, s)
		return
	}
	time.Sleep(2 * time.Second)
	tk, _ := json.Marshal(map[string]string{"confirm": "RELEASED"})
	t0 := time.Now()
	c, b, e = call(stb, "POST", "/ha/takeover", tk, "application/json")
	if e == nil && c != 200 {
		e = fmt.Errorf("status %d: %.300s", c, b)
	}
	chk("H12", "standby takes over after the release", e, fmt.Sprintf("%.1fs", time.Since(t0).Seconds()))
	if e != nil {
		finishReport(*out, lines, p, f, s)
		return
	}
	if e := login(stb); e != nil {
		chk("H13", "administrator can sign in on the new active node (users restored)", e, "")
		finishReport(*out, lines, p, f, s)
		return
	}
	st2, e := status(stb)
	if e == nil && (st2.Mode != "active" || st2.Epoch <= as.Epoch) {
		e = fmt.Errorf("mode %s epoch %d (old epoch %d)", st2.Mode, st2.Epoch, as.Epoch)
	}
	chk("H13", "new node is active with a higher epoch", e, fmt.Sprintf("epoch %d -> %d", as.Epoch, st2.Epoch))
	got, e := download(stb, id)
	if e == nil && !bytes.Equal(got, data) {
		e = fmt.Errorf("bytes differ")
	}
	chk("H14", "the file written before the switchover reads back identical on the new node", e, "")
	data2 := make([]byte, 1<<20)
	rand.Read(data2)
	id2, e := upload(stb, "ha-after-"+fmt.Sprint(time.Now().Unix())+".bin", data2)
	chk("H15", "the new node accepts writes", e, id2)
	if *vip != "" {
		ok := false
		for i := 0; i < 30 && !ok; i++ {
			if login(V) == nil {
				if vs, e := status(V); e == nil && vs.Node == st2.Node {
					ok = true
				}
			}
			if !ok {
				time.Sleep(time.Second)
			}
		}
		var e error
		if !ok {
			e = fmt.Errorf("the VIP did not move to %s within 30 s", st2.Node)
		}
		chk("H16", "VIP moved to the new active node", e, "")
	}
	// the old node must not write any more
	_, e = upload(act, "zombie.txt", []byte("x"))
	if e == nil {
		e = fmt.Errorf("the old node still accepts writes")
	} else {
		e = nil
	}
	chk("H17", "the old node refuses writes", e, "")
	// switch back
	c, b, e = call(stb, "POST", "/ha/release", nil, "")
	if e == nil && c != 200 && c != 204 {
		e = fmt.Errorf("status %d: %.200s", c, b)
	}
	chk("H18", "planned release on the new node (switch back)", e, "")
	time.Sleep(2 * time.Second)
	c, b, e = call(act, "POST", "/ha/takeover", tk, "application/json")
	if e == nil && c != 200 {
		e = fmt.Errorf("status %d: %.300s", c, b)
	}
	chk("H19", "original node takes over again", e, "")
	if login(act) == nil {
		got, e := download(act, id2)
		if e == nil && !bytes.Equal(got, data2) {
			e = fmt.Errorf("bytes differ")
		}
		chk("H20", "the file written on the other node is present after switching back", e, "")
	}
	finishReport(*out, lines, p, f, s)
}

func firstErr(es ...error) error {
	for _, e := range es {
		if e != nil {
			return e
		}
	}
	return nil
}

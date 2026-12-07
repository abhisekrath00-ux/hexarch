package ingest

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
	"github.com/hexmon/hexarch/internal/tlsutil"
)

// FTPS ingest: explicit FTP over TLS (AUTH TLS). Login and data are always
// encrypted (PROT P is required). Like SFTP it is upload-only: STOR works,
// RETR, DELE, RNFR, RMD and LIST return a permission error.

func (s *Server) tlsConfig() (*tls.Config, error) {
	c, err := tlsutil.Config(filepath.Join(s.App.Cfg.DataDir, "tls"))
	if err != nil {
		return nil, err
	}
	c.MinVersion = tls.VersionTLS12
	if s.App.DB.Setting("ingest_min_tls") == "1.3" {
		c.MinVersion = tls.VersionTLS13
	}
	return c, nil
}

func (s *Server) serveFTPS(ctx context.Context, ep core.IngestEndpoint) error {
	plain := strings.EqualFold(ep.Protocol, "ftp")
	var tc *tls.Config
	if plain {
		// Plain FTP sends passwords and data in clear text. It needs the endpoint to say protocol "ftp"
		// AND the global setting ftp_plain_allowed=true. Use it only on an isolated network.
		if !s.App.DB.SettingBool("ftp_plain_allowed") {
			return fmt.Errorf("endpoint %s uses plain FTP but setting ftp_plain_allowed is false", ep.Name)
		}
		s.App.Log.Printf("WARNING: plain FTP endpoint %s on port %d: passwords are sent unencrypted", ep.Name, ep.Port)
	} else {
		var err error
		if tc, err = s.tlsConfig(); err != nil {
			return err
		}
	}
	bind := ep.Bind
	if bind == "" {
		bind = "0.0.0.0"
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", bind, ep.Port))
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go (&ftpSession{s: s, ep: ep, tc: tc, ctrl: c, bind: bind, plain: plain}).run()
	}
}

type ftpSession struct {
	s       *Server
	ep      core.IngestEndpoint
	tc      *tls.Config
	plain   bool
	ctrl    net.Conn
	bind    string
	r       *bufio.Reader
	secure  bool
	protP   bool
	user    string
	project string
	authed  bool
	cwd     string
	pasv    net.Listener
	allo    int64 // size hint from ALLO, used to choose a set with room
	fails   int
}

func (f *ftpSession) say(code int, msg string) {
	f.ctrl.SetWriteDeadline(time.Now().Add(30 * time.Second))
	fmt.Fprintf(f.ctrl, "%d %s\r\n", code, msg)
}

func (f *ftpSession) run() {
	defer f.ctrl.Close()
	defer func() {
		if f.pasv != nil {
			f.pasv.Close()
		}
	}()
	f.r = bufio.NewReader(f.ctrl)
	f.cwd = "/"
	if f.plain {
		f.secure = true
		f.say(220, "HexArch ingest ready (plain FTP, not encrypted)")
	} else {
		f.say(220, "HexArch ingest ready (FTPS, use AUTH TLS)")
	}
	for {
		f.ctrl.SetReadDeadline(time.Now().Add(5 * time.Minute))
		line, err := f.r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd, arg := line, ""
		if i := strings.IndexByte(line, ' '); i > 0 {
			cmd, arg = line[:i], strings.TrimSpace(line[i+1:])
		}
		cmd = strings.ToUpper(cmd)
		if !f.handle(cmd, arg) {
			return
		}
	}
}

func (f *ftpSession) handle(cmd, arg string) bool {
	switch cmd {
	case "AUTH":
		if !strings.EqualFold(arg, "TLS") && !strings.EqualFold(arg, "TLS-C") {
			f.say(504, "only AUTH TLS is supported")
			return true
		}
		f.say(234, "starting TLS")
		t := tls.Server(f.ctrl, f.tc)
		t.SetDeadline(time.Now().Add(30 * time.Second))
		if err := t.Handshake(); err != nil {
			return false
		}
		t.SetDeadline(time.Time{})
		f.ctrl = t
		f.r = bufio.NewReader(t)
		f.secure = true
	case "PBSZ":
		f.say(200, "PBSZ=0")
	case "PROT":
		if strings.EqualFold(arg, "P") {
			f.protP = true
			f.say(200, "data channel will be encrypted")
		} else {
			f.say(534, "only PROT P is allowed")
		}
	case "USER":
		if !f.secure {
			f.say(530, "TLS required: send AUTH TLS first")
			return true
		}
		f.user = arg
		f.say(331, "password please")
	case "PASS":
		if !f.secure || f.user == "" {
			f.say(503, "bad sequence")
			return true
		}
		proj, ok := f.s.App.CheckIngestCred(f.ep.Name, f.user, arg)
		if !ok {
			f.s.App.Audit(f.user, f.ctrl.RemoteAddr().String(), "ingest.login", f.ep.Name, "denied", "ftps")
			time.Sleep(time.Second)
			f.fails++
			f.say(530, "login incorrect")
			return f.fails < 5
		}
		f.project, f.authed = proj, true
		f.say(230, "logged in")
	case "QUIT":
		f.say(221, "bye")
		return false
	case "NOOP":
		f.say(200, "ok")
	case "SYST":
		f.say(215, "UNIX Type: L8")
	case "FEAT":
		f.ctrl.Write([]byte("211-Features:\r\n AUTH TLS\r\n PBSZ\r\n PROT\r\n EPSV\r\n SIZE\r\n211 End\r\n"))
	case "OPTS", "TYPE", "MODE", "STRU":
		f.say(200, "ok")
	default:
		if !f.authed {
			f.say(530, "log in first")
			return true
		}
		return f.authedCmd(cmd, arg)
	}
	return true
}

func (f *ftpSession) abs(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = path.Join(f.cwd, p)
	}
	return path.Clean(p)
}

func (f *ftpSession) authedCmd(cmd, arg string) bool {
	switch cmd {
	case "PWD", "XPWD":
		f.say(257, strconv.Quote(f.cwd))
	case "CWD", "XCWD", "CDUP":
		if cmd == "CDUP" {
			arg = ".."
		}
		f.cwd = f.abs(arg)
		f.say(250, "ok")
	case "MKD", "XMKD":
		// folders are created implicitly by STOR; accept so clients do not fail
		f.say(257, strconv.Quote(f.abs(arg)))
	case "PASV", "EPSV":
		if f.pasv != nil {
			f.pasv.Close()
		}
		ln, err := f.listenData()
		if err != nil {
			f.say(425, "cannot open data port")
			return true
		}
		f.pasv = ln
		port := ln.Addr().(*net.TCPAddr).Port
		if cmd == "EPSV" {
			f.say(229, fmt.Sprintf("Entering Extended Passive Mode (|||%d|)", port))
			break
		}
		ip := f.ep.PublicIP
		if ip == "" {
			if h, _, err := net.SplitHostPort(f.ctrl.LocalAddr().String()); err == nil {
				ip = h
			}
		}
		p4 := net.ParseIP(ip).To4()
		if p4 == nil {
			f.say(425, "use EPSV")
			return true
		}
		f.say(227, fmt.Sprintf("Entering Passive Mode (%d,%d,%d,%d,%d,%d)", p4[0], p4[1], p4[2], p4[3], port>>8, port&255))
	case "ALLO":
		f.allo, _ = strconv.ParseInt(strings.Fields(arg + " 0")[0], 10, 64)
		f.say(200, "noted, the size is used to pick a set with room")
	case "STOR", "APPE":
		f.stor(arg)
	case "SIZE", "MDTM", "RETR", "DELE", "RMD", "XRMD", "RNFR", "RNTO", "LIST", "NLST", "MLSD", "MLST", "SITE":
		if cmd == "LIST" || cmd == "NLST" || cmd == "MLSD" {
			// empty listing keeps clients happy without exposing anything
			if c, err := f.dataConn(); err == nil {
				f.say(150, "empty listing")
				c.Close()
				f.say(226, "done")
				return true
			}
		}
		f.say(550, "permission denied: upload only")
	default:
		f.say(502, "not implemented")
	}
	return true
}

func (f *ftpSession) listenData() (net.Listener, error) {
	host := f.bind
	if h, _, err := net.SplitHostPort(f.ctrl.LocalAddr().String()); err == nil {
		host = h
	}
	if f.ep.PasvMin > 0 && f.ep.PasvMax >= f.ep.PasvMin {
		for p := f.ep.PasvMin; p <= f.ep.PasvMax; p++ {
			if ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p))); err == nil {
				return ln, nil
			}
		}
		return nil, fmt.Errorf("no free passive port")
	}
	return net.Listen("tcp", net.JoinHostPort(host, "0"))
}

func (f *ftpSession) dataConn() (net.Conn, error) {
	if f.pasv == nil {
		return nil, fmt.Errorf("no PASV")
	}
	ln := f.pasv
	f.pasv = nil
	defer ln.Close()
	if tl, ok := ln.(*net.TCPListener); ok {
		tl.SetDeadline(time.Now().Add(30 * time.Second))
	}
	c, err := ln.Accept()
	if err != nil {
		return nil, err
	}
	if f.plain {
		return c, nil
	}
	if f.protP {
		t := tls.Server(c, f.tc)
		t.SetDeadline(time.Now().Add(30 * time.Second))
		if err := t.Handshake(); err != nil {
			c.Close()
			return nil, err
		}
		t.SetDeadline(time.Time{})
		return t, nil
	}
	c.Close()
	return nil, fmt.Errorf("PROT P required")
}

func (f *ftpSession) stor(arg string) {
	if !f.protP && !f.plain {
		f.say(534, "PROT P required: data must be encrypted")
		return
	}
	if f.s.App.IsStandby() || f.s.App.Frozen() != "" {
		f.say(421, "archive is not accepting writes right now, retry later")
		return
	}
	if f.pasv == nil {
		f.say(425, "use PASV or EPSV first")
		return
	}
	full := f.abs(arg)
	name := path.Base(full)
	sub := strings.Trim(path.Dir(full), "/.")
	f.say(150, "send the file")
	dc, err := f.dataConn()
	if err != nil {
		f.say(425, "data connection failed")
		return
	}
	// Streamed straight into the archive: no temporary copy, so a file of any size
	// needs no spool space. A dropped connection stores nothing (re-send the file).
	rec, err := f.s.App.Put(core.PutReq{Project: f.project, Name: name, Folder: sub, Body: dc, User: f.user, Source: f.ep.Name, Endpoint: f.ep.Name, Size: f.allo, AcqTime: time.Now()})
	f.allo = 0
	dc.Close()
	if err != nil {
		f.s.App.Alert("WARNING", "ingest.failed", name, fmt.Sprintf("FTPS upload %s by %s was rejected: %v", name, f.user, err), "Check the archive state and ask the sender to retry.", "ingest.ftps."+name)
		f.say(550, "rejected: "+err.Error())
		return
	}
	if len(rec.Notices) > 0 {
		f.say(226, "stored. "+strings.Join(rec.Notices, " "))
		return
	}
	f.say(226, "stored")
}

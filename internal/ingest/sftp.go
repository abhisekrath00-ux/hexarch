// Package ingest runs the SFTP ingest endpoints. Devices (cameras, scanners,
// instruments) upload with a per-endpoint user name and password; every
// finished file is stored through the normal write path, so it gets the same
// copies, checksums and policy as an upload from the web UI.
package ingest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Server struct {
	App *core.App
}

func hostKey(dir string) (ssh.Signer, error) {
	p := filepath.Join(dir, "sftp_host_key.pem")
	if b, err := os.ReadFile(p); err == nil {
		return ssh.ParsePrivateKey(b)
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalECPrivateKey(k)
	pemb := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	os.MkdirAll(dir, 0o750)
	if err := os.WriteFile(p, pemb, 0o600); err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(pemb)
}

// Run starts every enabled endpoint and blocks until ctx ends.
func (s *Server) Run(ctx context.Context) {
	for _, ep := range s.App.Cfg.Ingest {
		if !ep.Enabled || ep.Port == 0 {
			continue
		}
		ep := ep
		go func() {
			serve := s.serve
			if strings.EqualFold(ep.Protocol, "ftps") || strings.EqualFold(ep.Protocol, "ftp") {
				serve = s.serveFTPS
			}
			if err := serve(ctx, ep); err != nil && ctx.Err() == nil {
				s.App.Log.Printf("sftp endpoint %s: %v", ep.Name, err)
			}
		}()
	}
	<-ctx.Done()
}

func (s *Server) serve(ctx context.Context, ep core.IngestEndpoint) error {
	signer, err := hostKey(filepath.Join(s.App.Cfg.DataDir, "tls"))
	if err != nil {
		return err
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
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			proj, ok := s.App.CheckIngestCred(ep.Name, c.User(), string(pw))
			if !ok {
				s.App.Audit(c.User(), c.RemoteAddr().String(), "ingest.login", ep.Name, "denied", "")
				time.Sleep(time.Second)
				return nil, errors.New("denied")
			}
			return &ssh.Permissions{Extensions: map[string]string{"project": proj}}, nil
		},
	}
	cfg.AddHostKey(signer)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.conn(c, cfg, ep)
	}
}

func (s *Server) conn(c net.Conn, cfg *ssh.ServerConfig, ep core.IngestEndpoint) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	project := sc.Permissions.Extensions["project"]
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		ch, rq, _ := nc.Accept()
		go func() {
			for r := range rq {
				ok := r.Type == "subsystem" && len(r.Payload) > 4 && string(r.Payload[4:]) == "sftp"
				r.Reply(ok, nil)
			}
		}()
		h := &handler{s: s, ep: ep, project: project, user: sc.User()}
		srv := sftp.NewRequestServer(ch, sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h})
		srv.Serve()
		srv.Close()
	}
}

type handler struct {
	s       *Server
	ep      core.IngestEndpoint
	project string
	user    string
}

func (h *handler) Fileread(r *sftp.Request) (io.ReaderAt, error) { return nil, os.ErrPermission }

func (h *handler) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if h.s.App.IsStandby() || h.s.App.Frozen() != "" {
		return nil, errors.New("archive is not accepting writes right now, retry later")
	}
	name := path.Base(r.Filepath)
	sub := strings.Trim(path.Dir(r.Filepath), "/.")
	tmp, err := os.CreateTemp(filepath.Join(h.s.App.Cfg.DataDir), "sftp-*")
	if err != nil {
		return nil, err
	}
	return &upload{f: tmp, h: h, name: name, sub: sub}, nil
}

type upload struct {
	f         *os.File
	h         *handler
	name, sub string
}

func (u *upload) WriteAt(p []byte, off int64) (int, error) { return u.f.WriteAt(p, off) }

// Close is called by pkg/sftp when the client closes the file.
func (u *upload) Close() error {
	defer os.Remove(u.f.Name())
	if err := u.f.Sync(); err != nil {
		return err
	}
	u.f.Close()
	_, err := u.h.s.App.IngestFile(u.h.ep.Name, u.h.project, u.sub, u.name, u.f.Name(), u.h.user)
	if err != nil {
		u.h.s.App.Alert("WARNING", "ingest.failed", u.name, fmt.Sprintf("SFTP upload %s by %s was rejected: %v", u.name, u.h.user, err), "Check the archive state and ask the sender to retry.", "ingest.sftp."+u.name)
		return err
	}
	return nil
}

func (h *handler) Filecmd(r *sftp.Request) error {
	switch r.Method {
	case "Mkdir", "Setstat":
		return nil
	}
	return os.ErrPermission // no rename, delete or overwrite of archived data
}

func (h *handler) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	return emptyList{}, nil
}

type emptyList struct{}

func (emptyList) ListAt(f []os.FileInfo, off int64) (int, error) { return 0, io.EOF }

var _ fs.FileInfo = nil

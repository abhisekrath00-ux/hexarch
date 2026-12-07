package core

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Time handling for an air-gapped site.
//
//	time_mode = host    the server clock is the reference (default); HexArch only watches for clock jumps
//	time_mode = ntp     measure the offset against LAN NTP servers (ntp_servers) and alert on drift
//	ntp_server_enabled  serve time to other machines from this server (SNTP, UDP 123), a "virtual clock" for the LAN
//
// HexArch never steps the OS clock itself; chrony or w32time does that. The status and alerts tell the operator when the clock is wrong.

const ntpEpochOffset = 2208988800

type TimeStatus struct {
	Mode          string   `json:"mode"`
	Servers       []string `json:"servers"`
	OffsetSec     float64  `json:"offset_s"`
	Reachable     int      `json:"servers_reachable"`
	LastCheck     int64    `json:"last_check"`
	Synced        bool     `json:"synced"`
	ServerEnabled bool     `json:"ntp_server_enabled"`
	ServerAddr    string   `json:"ntp_server_addr"`
	ServerStratum int      `json:"ntp_server_stratum"`
	Served        int64    `json:"ntp_requests_served"`
	JumpDetected  bool     `json:"clock_jump_detected"`
	Now           int64    `json:"now"`
	Message       string   `json:"message"`
}

type timeState struct {
	mu        sync.Mutex
	offset    float64
	reachable int
	last      int64
	jump      bool
	srv       *ntpServer
	srvAddr   string
	lastWall  time.Time
	synced    atomic.Bool
}

func toNTP(t time.Time) uint64 {
	s := uint64(t.Unix()) + ntpEpochOffset
	f := uint64(float64(t.Nanosecond()) / 1e9 * (1 << 32))
	return s<<32 | f
}

func fromNTP(v uint64) time.Time {
	s := int64(v>>32) - ntpEpochOffset
	f := float64(v&0xffffffff) / (1 << 32)
	return time.Unix(s, int64(f*1e9))
}

// SNTPQuery asks one server for the time and returns the clock offset (server minus local) and its stratum.
func SNTPQuery(addr string, timeout time.Duration) (offset time.Duration, stratum int, err error) {
	if !strings.Contains(addr, ":") {
		addr += ":123"
	}
	c, err := net.DialTimeout("udp", addr, timeout)
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	req := make([]byte, 48)
	req[0] = 0x23 // LI 0, version 4, mode 3 client
	t1 := time.Now()
	binary.BigEndian.PutUint64(req[40:], toNTP(t1))
	if _, err = c.Write(req); err != nil {
		return
	}
	resp := make([]byte, 48)
	n, err := c.Read(resp)
	t4 := time.Now()
	if err != nil {
		return
	}
	if n < 48 {
		return 0, 0, errors.New("short NTP reply")
	}
	if resp[0]&7 != 4 && resp[0]&7 != 5 {
		return 0, 0, errors.New("not an NTP server reply")
	}
	if resp[1] == 0 || resp[1] > 15 {
		return 0, 0, errors.New("server is not synchronised (stratum 0 or 16)")
	}
	t2 := fromNTP(binary.BigEndian.Uint64(resp[32:]))
	t3 := fromNTP(binary.BigEndian.Uint64(resp[40:]))
	offset = (t2.Sub(t1) + t3.Sub(t4)) / 2
	return offset, int(resp[1]), nil
}

type ntpServer struct {
	pc      net.PacketConn
	stratum func() int
	mu      sync.Mutex
	served  int64
}

func startNTPServer(listen string, stratum func() int) (*ntpServer, error) {
	pc, err := net.ListenPacket("udp", listen)
	if err != nil {
		return nil, err
	}
	s := &ntpServer{pc: pc, stratum: stratum}
	go s.loop()
	return s, nil
}

func (s *ntpServer) addr() string { return s.pc.LocalAddr().String() }
func (s *ntpServer) close()       { s.pc.Close() }
func (s *ntpServer) count() int64 { s.mu.Lock(); defer s.mu.Unlock(); return s.served }

func (s *ntpServer) loop() {
	buf := make([]byte, 512)
	for {
		n, from, err := s.pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if n < 48 || buf[0]&7 != 3 {
			continue
		}
		rx := time.Now()
		r := make([]byte, 48)
		r[0] = 0x24 // LI 0, version 4, mode 4 server
		r[1] = byte(s.stratum())
		r[2] = 6    // poll
		r[3] = 0xEC // precision about 1 microsecond
		copy(r[12:16], []byte("LOCL"))
		binary.BigEndian.PutUint64(r[16:], toNTP(rx))
		copy(r[24:32], buf[40:48]) // originate = client transmit
		binary.BigEndian.PutUint64(r[32:], toNTP(rx))
		binary.BigEndian.PutUint64(r[40:], toNTP(time.Now()))
		s.pc.WriteTo(r, from)
		s.mu.Lock()
		s.served++
		s.mu.Unlock()
	}
}

func splitServers(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == ';' }) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// timeCheck runs one measurement round. It is separate from the loop so tests call it directly.
func (a *App) timeCheck() {
	st := &a.tstate
	mode := a.DB.Setting("time_mode")
	servers := splitServers(a.DB.Setting("ntp_servers"))
	st.mu.Lock()
	// clock jump: wall clock moved differently from the monotonic clock between two checks
	nowT := time.Now()
	if !st.lastWall.IsZero() {
		wall := nowT.Round(0).Sub(st.lastWall.Round(0))
		mono := nowT.Sub(st.lastWall)
		if d := wall - mono; d > 5*time.Second || d < -5*time.Second {
			st.jump = true
			a.Alert("WARNING", "time.jump", "host", fmt.Sprintf("The server clock was stepped by %.0f seconds. Check time synchronisation.", d.Seconds()), "Confirm the clock is right; timestamps in the audit log around this moment may be off.", "time.jump")
		}
	}
	st.lastWall = nowT
	st.mu.Unlock()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.last = now()
	if mode != "ntp" || len(servers) == 0 {
		st.offset, st.reachable = 0, 0
		st.synced.Store(false)
		a.ClearAlert("time.drift")
		a.ClearAlert("time.unreachable")
		return
	}
	var offs []float64
	for _, s := range servers {
		if o, _, err := SNTPQuery(s, 3*time.Second); err == nil {
			offs = append(offs, o.Seconds())
		}
	}
	st.reachable = len(offs)
	st.synced.Store(len(offs) > 0)
	if len(offs) == 0 {
		st.synced.Store(false)
		a.Alert("WARNING", "time.unreachable", "ntp", "None of the configured NTP servers answered. The server clock cannot be checked.", "Check the NTP server address and the network. Clock keeps running from the host.", "time.unreachable")
		return
	}
	a.ClearAlert("time.unreachable")
	sort.Float64s(offs)
	st.offset = offs[len(offs)/2]
	ms := math.Abs(st.offset) * 1000
	switch {
	case ms >= float64(a.DB.SettingInt("time_drift_crit_ms")):
		a.Alert("CRITICAL", "time.drift", "host", fmt.Sprintf("Server clock is off by %.1f s against the NTP reference.", st.offset), "Correct the clock (chrony or w32time). Wrong time makes audit records unreliable.", "time.drift")
	case ms >= float64(a.DB.SettingInt("time_drift_warn_ms")):
		a.Alert("WARNING", "time.drift", "host", fmt.Sprintf("Server clock is off by %.2f s against the NTP reference.", st.offset), "Check chrony or w32time.", "time.drift")
	default:
		a.ClearAlert("time.drift")
	}
}

// syncNTPServer starts or stops the built-in NTP server to match the settings.
func (a *App) syncNTPServer() {
	st := &a.tstate
	want := a.DB.SettingBool("ntp_server_enabled")
	listen := a.DB.Setting("ntp_server_listen")
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.srv != nil && (!want || st.srvAddr != listen) {
		st.srv.close()
		st.srv, st.srvAddr = nil, ""
		a.Log.Printf("NTP server stopped")
	}
	if want && st.srv == nil {
		srv, err := startNTPServer(listen, func() int {
			if st.synced.Load() {
				return 3
			}
			return 10 // free-running on the host clock: "local clock" stratum
		})
		if err != nil {
			a.Alert("WARNING", "ntp.server", "ntp", "Built-in NTP server could not start on "+listen+": "+err.Error(), "Port 123 needs the NET_BIND_SERVICE capability or root. Use a different port in Settings or fix the permission.", "ntp.server")
			return
		}
		a.ClearAlert("ntp.server")
		st.srv, st.srvAddr = srv, listen
		a.Log.Printf("NTP server listening on %s", srv.addr())
	}
}

func (a *App) timeLoop(ctx context.Context) {
	tk := time.NewTicker(60 * time.Second)
	defer tk.Stop()
	a.syncNTPServer()
	a.timeCheck()
	for {
		select {
		case <-ctx.Done():
			a.tstate.mu.Lock()
			if a.tstate.srv != nil {
				a.tstate.srv.close()
			}
			a.tstate.mu.Unlock()
			return
		case <-tk.C:
			a.syncNTPServer()
			a.timeCheck()
		}
	}
}

// ApplyTimeSettings re-evaluates the NTP server and the offset right after a settings change.
func (a *App) ApplyTimeSettings() {
	a.syncNTPServer()
	a.timeCheck()
}

func (a *App) TimeStatus() TimeStatus {
	st := &a.tstate
	st.mu.Lock()
	defer st.mu.Unlock()
	ts := TimeStatus{Mode: a.DB.Setting("time_mode"), Servers: splitServers(a.DB.Setting("ntp_servers")), OffsetSec: st.offset, Reachable: st.reachable, LastCheck: st.last, ServerEnabled: a.DB.SettingBool("ntp_server_enabled"), JumpDetected: st.jump, Now: time.Now().Unix()}
	if st.srv != nil {
		ts.ServerAddr = st.srv.addr()
		ts.Served = st.srv.count()
		ts.ServerStratum = 10
		if ts.Mode == "ntp" && st.reachable > 0 {
			ts.ServerStratum = 3
		}
	}
	switch ts.Mode {
	case "ntp":
		ts.Synced = st.reachable > 0 && math.Abs(st.offset)*1000 < float64(a.DB.SettingInt("time_drift_warn_ms"))
		ts.Message = "Clock is compared with the configured NTP servers."
	default:
		ts.Synced = true
		ts.Message = "The server uses its own (host) clock as the reference."
	}
	return ts
}

// ChronyConf returns a chrony configuration matching the settings, to be installed by the operator.
func (a *App) ChronyConf() string {
	var b strings.Builder
	b.WriteString("# generated by HexArch; copy to /etc/chrony/chrony.conf and restart chronyd\n")
	servers := splitServers(a.DB.Setting("ntp_servers"))
	if a.DB.Setting("time_mode") == "ntp" && len(servers) > 0 {
		for _, s := range servers {
			fmt.Fprintf(&b, "server %s iburst\n", s)
		}
	} else {
		b.WriteString("# no upstream: the host clock is the reference\nlocal stratum 10\n")
	}
	b.WriteString("makestep 1.0 3\nrtcsync\ndriftfile /var/lib/chrony/drift\n")
	if a.DB.SettingBool("ntp_server_enabled") {
		b.WriteString("allow\nlocal stratum 10\n")
	}
	return b.String()
}

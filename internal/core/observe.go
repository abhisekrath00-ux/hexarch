package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- log manager: every log line goes to stderr and into the catalog database ----------

type logWriter struct {
	a    *App
	ch   chan string
	json bool // HEXARCH_LOG_JSON=1: structured lines for a log shipper, see docs/OBSERVABILITY.md
}

// stripLogPrefix removes the "[hexarch] 2026/12/07 20:23:03 " prefix the standard logger adds,
// leaving the message the operator cares about.
func stripLogPrefix(l string) string {
	msg := l
	if i := strings.Index(l, "] "); i >= 0 && strings.HasPrefix(l, "[") {
		msg = l[i+2:]
		if len(msg) > 20 && msg[4] == '/' {
			msg = msg[20:]
		}
	}
	return msg
}

func (w *logWriter) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\n")
	if w.json {
		// One JSON object per line: the level and the message are fields, so a shipper
		// (Vector in the optional observability profile) does not have to guess them from text.
		rec, err := json.Marshal(map[string]string{
			"ts":      time.Now().UTC().Format(time.RFC3339Nano),
			"level":   strings.ToLower(logLevel(line)),
			"service": "hexarch",
			"msg":     stripLogPrefix(line),
		})
		if err == nil {
			os.Stderr.Write(append(rec, '\n'))
		} else {
			os.Stderr.Write(p)
		}
	} else {
		os.Stderr.Write(p)
	}
	select {
	case w.ch <- line:
	default: // never block the caller; a dropped line is still on stderr
	}
	return len(p), nil
}

func logLevel(line string) string {
	u := strings.ToUpper(line)
	switch {
	case strings.Contains(u, "ALERT CRITICAL"), strings.Contains(u, "PANIC"), strings.Contains(u, "FATAL"):
		return "CRITICAL"
	case strings.Contains(u, "ALERT WARNING"), strings.Contains(u, "WARN"), strings.Contains(u, "ERROR"), strings.Contains(u, "FAIL"):
		return "WARNING"
	}
	return "INFO"
}

// startLogStore redirects a.Log into the database and runs the writer and pruner.
func (a *App) startLogStore() {
	w := &logWriter{a: a, ch: make(chan string, 4096), json: os.Getenv("HEXARCH_LOG_JSON") == "1"}
	a.Log.SetOutput(w)
	a.Go(func(ctx context.Context) {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		prune := time.NewTicker(time.Hour)
		defer prune.Stop()
		var batch []string
		flush := func() {
			for _, l := range batch {
				a.DB.Exec(`INSERT INTO logs(ts,level,src,msg) VALUES(?,?,?,?)`, now(), logLevel(l), "app", stripLogPrefix(l))
			}
			batch = batch[:0]
		}
		for {
			select {
			case <-ctx.Done():
				for len(w.ch) > 0 {
					batch = append(batch, <-w.ch)
				}
				flush()
				return
			case l := <-w.ch:
				batch = append(batch, l)
				if len(batch) >= 200 {
					flush()
				}
			case <-t.C:
				flush()
			case <-prune.C:
				days := a.DB.SettingInt("log_retention_days")
				if days > 0 {
					a.DB.Exec(`DELETE FROM logs WHERE ts<?`, now()-int64(days)*86400)
				}
				a.DB.Exec(`DELETE FROM metrics WHERE ts<?`, now()-int64(a.DB.SettingInt("metrics_retention_days"))*86400)
			}
		}
	})
}

type LogRow struct {
	ID    int64  `json:"id"`
	TS    int64  `json:"ts"`
	Level string `json:"level"`
	Src   string `json:"src"`
	Msg   string `json:"message"`
}

// QueryLogs filters the stored log. q is a case-insensitive substring; level is a minimum (INFO, WARNING, CRITICAL).
func (a *App) QueryLogs(q, level string, since, until int64, limit int) []LogRow {
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	where := []string{"1=1"}
	var args []any
	if q != "" {
		where = append(where, "msg LIKE ?")
		args = append(args, "%"+q+"%")
	}
	switch strings.ToUpper(level) {
	case "WARNING":
		where = append(where, "level IN ('WARNING','CRITICAL')")
	case "CRITICAL":
		where = append(where, "level='CRITICAL'")
	}
	if since > 0 {
		where = append(where, "ts>=?")
		args = append(args, since)
	}
	if until > 0 {
		where = append(where, "ts<=?")
		args = append(args, until)
	}
	args = append(args, limit)
	rows, err := a.DB.Query(`SELECT id,ts,level,src,msg FROM logs WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []LogRow
	for rows.Next() {
		var r LogRow
		rows.Scan(&r.ID, &r.TS, &r.Level, &r.Src, &r.Msg)
		out = append(out, r)
	}
	return out
}

type LogBucket struct {
	TS       int64 `json:"ts"`
	Info     int   `json:"info"`
	Warning  int   `json:"warning"`
	Critical int   `json:"critical"`
}

// LogHistogram counts log lines per bucket, for the log visualiser.
func (a *App) LogHistogram(hours int, bucketMin int) []LogBucket {
	if hours <= 0 {
		hours = 24
	}
	if bucketMin <= 0 {
		bucketMin = 60
	}
	since := now() - int64(hours)*3600
	rows, err := a.DB.Query(`SELECT ts,level FROM logs WHERE ts>=?`, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	bs := int64(bucketMin) * 60
	m := map[int64]*LogBucket{}
	for rows.Next() {
		var ts int64
		var lv string
		rows.Scan(&ts, &lv)
		k := ts / bs * bs
		b := m[k]
		if b == nil {
			b = &LogBucket{TS: k}
			m[k] = b
		}
		switch lv {
		case "CRITICAL":
			b.Critical++
		case "WARNING":
			b.Warning++
		default:
			b.Info++
		}
	}
	var out []LogBucket
	for k := now() / bs * bs; k >= since/bs*bs; k -= bs {
		if b := m[k]; b != nil {
			out = append(out, *b)
		} else {
			out = append(out, LogBucket{TS: k})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

// ---------- host monitor: CPU load, memory, temperatures, with over-temperature shutdown ----------

type HostStats struct {
	Load1      float64            `json:"load1"`
	CPUs       int                `json:"cpus"`
	MemTotalMB int64              `json:"mem_total_mb"`
	MemAvailMB int64              `json:"mem_available_mb"`
	Temps      map[string]float64 `json:"temps_c"`
	MaxTempC   float64            `json:"max_temp_c"`
	UptimeSec  int64              `json:"uptime_s"`
	Source     string             `json:"source"`
}

// Overridable for tests.
var (
	hostRoot    = "/"
	runShutdown = func(cmd string) error {
		if runtime.GOOS == "windows" {
			if cmd == "systemctl poweroff" {
				cmd = "shutdown /s /t 30 /c \"HexArch: over-temperature shutdown\""
			}
			return exec.Command("cmd", "/C", cmd).Run()
		}
		return exec.Command("sh", "-c", cmd).Run()
	}
	hostTempExtra = func() map[string]float64 { return nil } // ipmitool / lm-sensors plug-in point
)

func readFileStr(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

func (a *App) HostStats() HostStats {
	h := HostStats{CPUs: runtime.NumCPU(), Temps: map[string]float64{}, Source: "linux /proc and /sys"}
	if runtime.GOOS != "linux" {
		h.Source = "limited on " + runtime.GOOS
	}
	if f := strings.Fields(readFileStr(hostRoot + "proc/loadavg")); len(f) > 0 {
		h.Load1, _ = strconv.ParseFloat(f[0], 64)
	}
	for _, l := range strings.Split(readFileStr(hostRoot+"proc/meminfo"), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			h.MemTotalMB = kb / 1024
		case "MemAvailable:":
			h.MemAvailMB = kb / 1024
		}
	}
	if f := strings.Fields(readFileStr(hostRoot + "proc/uptime")); len(f) > 0 {
		u, _ := strconv.ParseFloat(f[0], 64)
		h.UptimeSec = int64(u)
	}
	// thermal zones and hwmon sensors (CPU, chipset, memory, PSU where the board exposes them)
	for _, base := range []string{"sys/class/thermal/thermal_zone*", "sys/class/hwmon/hwmon*/temp*_input"} {
		for _, p := range globAbs(hostRoot + base) {
			var name, val string
			if strings.Contains(base, "thermal") {
				name = readFileStr(p + "/type")
				val = readFileStr(p + "/temp")
			} else {
				dir := p[:strings.LastIndex(p, "/")]
				lbl := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], "_input")
				name = readFileStr(dir+"/name") + "/" + lbl
				if l := readFileStr(dir + "/" + lbl + "_label"); l != "" {
					name = readFileStr(dir+"/name") + "/" + l
				}
				val = readFileStr(p)
			}
			if v, err := strconv.ParseFloat(val, 64); err == nil && v > 0 {
				h.Temps[name] = v / 1000
			}
		}
	}
	for k, v := range hostTempExtra() {
		h.Temps[k] = v
	}
	for _, v := range h.Temps {
		if v > h.MaxTempC {
			h.MaxTempC = v
		}
	}
	return h
}

func globAbs(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	sort.Strings(m)
	return m
}

// hostTick samples the host once and applies the over-temperature policy.
func (a *App) hostTick(over *int) {
	h := a.HostStats()
	t := now()
	a.DB.Exec(`INSERT INTO metrics(ts,k,v) VALUES(?,?,?)`, t, "host.load1", h.Load1)
	if h.MemTotalMB > 0 {
		a.DB.Exec(`INSERT INTO metrics(ts,k,v) VALUES(?,?,?)`, t, "host.mem_used_pct", 100*float64(h.MemTotalMB-h.MemAvailMB)/float64(h.MemTotalMB))
	}
	if h.MaxTempC > 0 {
		a.DB.Exec(`INSERT INTO metrics(ts,k,v) VALUES(?,?,?)`, t, "host.temp_max_c", h.MaxTempC)
	}
	warn := float64(a.DB.SettingInt("host_temp_warn_c"))
	crit := float64(a.DB.SettingInt("host_temp_crit_c"))
	switch {
	case h.MaxTempC >= crit && crit > 0:
		*over++
		a.Alert("CRITICAL", "host.overtemp", "host", fmt.Sprintf("Server temperature is %.0f C (limit %.0f C).", h.MaxTempC, crit), "Check cooling and the room temperature.", "host.overtemp")
		if *over >= 3 && a.DB.SettingBool("over_temp_shutdown") {
			a.Freeze("over-temperature shutdown")
			a.Audit("system", "", "host.shutdown", "host", "ok", fmt.Sprintf("%.0f C", h.MaxTempC))
			a.Log.Printf("ALERT CRITICAL over-temperature %.0f C: stopping writes and shutting down", h.MaxTempC)
			if cmd := a.DB.Setting("shutdown_command"); cmd != "" {
				time.Sleep(2 * time.Second) // let in-flight writes finish and the log flush
				runShutdown(cmd)
			}
		}
	case h.MaxTempC >= warn && warn > 0:
		*over = 0
		a.Alert("WARNING", "host.temp", "host", fmt.Sprintf("Server temperature is %.0f C (warning at %.0f C).", h.MaxTempC, warn), "Check cooling.", "host.temp")
		a.ClearAlert("host.overtemp")
	default:
		*over = 0
		a.ClearAlert("host.temp")
		a.ClearAlert("host.overtemp")
	}
	if h.MemTotalMB > 0 && float64(h.MemAvailMB)/float64(h.MemTotalMB) < 0.05 {
		a.Alert("WARNING", "host.memory", "host", "Less than 5% of server memory is available.", "Check for a runaway process.", "host.memory")
	} else {
		a.ClearAlert("host.memory")
	}
}

func (a *App) hostLoop(ctx context.Context) {
	over := 0
	sec := a.DB.SettingInt("host_poll_seconds")
	if sec < 1 {
		sec = 30
	}
	t := time.NewTicker(time.Duration(sec) * time.Second)
	defer t.Stop()
	a.hostTick(&over)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.hostTick(&over)
		}
	}
}

type MetricPoint struct {
	TS int64   `json:"ts"`
	V  float64 `json:"v"`
}

func (a *App) MetricHistory(k string, hours int) []MetricPoint {
	if hours <= 0 {
		hours = 24
	}
	rows, err := a.DB.Query(`SELECT ts,v FROM metrics WHERE k=? AND ts>=? ORDER BY ts`, k, now()-int64(hours)*3600)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []MetricPoint
	for rows.Next() {
		var p MetricPoint
		rows.Scan(&p.TS, &p.V)
		out = append(out, p)
	}
	return out
}

// ---------- Prometheus text exposition ----------

// ---------- Prometheus exposition ----------
//
// One place decides every metric name, its type and its help text, so a dashboard or an
// alert rule has a stable name to reference. Counters end in _total and never go down.
// Storage metrics are per disk, per set and for the pool as a whole; server metrics cover the
// service, the catalog, jobs, alerts and the log pipeline.
type promOut struct {
	b     bytes.Buffer
	typed map[string]bool
}

func (p *promOut) family(name, typ, help string) {
	if p.typed[name] {
		return
	}
	p.typed[name] = true
	fmt.Fprintf(&p.b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}
func (p *promOut) sample(name string, v float64, labels string) {
	fmt.Fprintf(&p.b, "%s%s %g\n", name, labels, v)
}
func (p *promOut) gauge(name, help string, v float64, labels string) {
	p.family(name, "gauge", help)
	p.sample(name, v, labels)
}
func (p *promOut) counter(name, help string, v float64, labels string) {
	p.family(name, "counter", help)
	p.sample(name, v, labels)
}

func (a *App) PrometheusText() string {
	p := &promOut{typed: map[string]bool{}}
	p.gauge("hexarch_up", "1 when the service answers", 1, "")
	p.gauge("hexarch_build_info", "Build information, always 1", 1, fmt.Sprintf(`{version=%q,node=%q}`, Version, a.Cfg.NodeID))
	p.gauge("hexarch_uptime_seconds", "Seconds since the service started", time.Since(a.StartedAt).Seconds(), "")
	p.gauge("hexarch_catalog_replica", "1 when this node's catalog is a read-only replica (standby)", boolf(a.DB.Replica), "")

	// ---- the archive: files, sets, disks, pool
	var files, users int
	var fileBytes int64
	a.DB.QueryRow(`SELECT count(*), COALESCE(SUM(plain_size),0) FROM files WHERE deleted=0 AND is_current=1`).Scan(&files, &fileBytes)
	a.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&users)
	p.gauge("hexarch_files", "Current files in the archive", float64(files), "")
	p.gauge("hexarch_files_bytes", "Current plain size of the archive", float64(fileBytes), "")

	type setRow struct {
		id, profile, state string
		serviceMode        int
		lastScrub          int64
	}
	if rows, err := a.DB.Query(`SELECT set_id, profile, state, service_mode, COALESCE(last_scrub,0) FROM sets`); err == nil {
		for rows.Next() {
			var r setRow
			if rows.Scan(&r.id, &r.profile, &r.state, &r.serviceMode, &r.lastScrub) != nil {
				continue
			}
			lbl := fmt.Sprintf(`{set=%q,protection=%q}`, r.id, r.profile)
			p.gauge("hexarch_set_healthy", "1 when the set is HEALTHY and serving reads", boolf(r.state == "HEALTHY"), lbl)
			p.gauge("hexarch_set_service_mode", "1 when the set is in service mode (rebuild or scrub in progress)", boolf(r.serviceMode == 1), lbl)
			if r.lastScrub > 0 {
				p.gauge("hexarch_set_scrub_age_seconds", "Seconds since the last completed scrub of this set", time.Since(time.Unix(r.lastScrub, 0)).Seconds(), lbl)
			}
		}
		rows.Close()
	}
	if rows, err := a.DB.Query(`SELECT set_id, count(*), COALESCE(SUM(plain_size),0) FROM files WHERE deleted=0 AND is_current=1 GROUP BY set_id`); err == nil {
		for rows.Next() {
			var id string
			var n int
			var b int64
			if rows.Scan(&id, &n, &b) != nil {
				continue
			}
			lbl := fmt.Sprintf(`{set=%q}`, id)
			p.gauge("hexarch_set_files", "Files whose current copy lives on this set", float64(n), lbl)
			p.gauge("hexarch_set_bytes", "Plain bytes whose current copy lives on this set", float64(b), lbl)
		}
		rows.Close()
	}

	disks := a.ListDisks(false)
	online, total := 0, len(disks)
	var poolSize, poolFree int64
	p.family("hexarch_disk_state", "gauge", "1 when the disk is ONLINE")
	p.family("hexarch_disk_free_bytes", "gauge", "Free bytes on the disk")
	p.family("hexarch_disk_size_bytes", "gauge", "Size of the disk")
	p.family("hexarch_disk_temp_celsius", "gauge", "Disk temperature in degrees Celsius")
	p.family("hexarch_disk_errors_total", "counter", "I/O errors the catalog recorded for this disk")
	p.family("hexarch_disk_power_on_hours", "gauge", "Power-on hours reported by the disk")
	p.family("hexarch_disk_smart_ok", "gauge", "1 when SMART reports the disk as healthy")
	for _, d := range disks {
		if d.State == "ONLINE" {
			online++
			poolSize += d.SizeBytes
			poolFree += d.FreeBytes
		}
		p.sample("hexarch_disk_state", boolf(d.State == "ONLINE"), fmt.Sprintf(`{disk=%q,bay="%d",state=%q}`, d.DiskID, d.Bay, d.State))
		dl := fmt.Sprintf(`{disk=%q}`, d.DiskID)
		p.sample("hexarch_disk_free_bytes", float64(d.FreeBytes), dl)
		p.sample("hexarch_disk_size_bytes", float64(d.SizeBytes), dl)
		p.sample("hexarch_disk_temp_celsius", d.TempC, dl)
		p.sample("hexarch_disk_errors_total", float64(d.ErrorCount), dl)
		p.sample("hexarch_disk_power_on_hours", float64(d.PowerOnH), dl)
		p.sample("hexarch_disk_smart_ok", boolf(strings.EqualFold(d.SmartStatus, "ok") || d.SmartStatus == "PASSED"), dl)
	}
	p.gauge("hexarch_disks_total", "Disks the catalog knows about", float64(total), "")
	p.gauge("hexarch_disks_online", "Disks currently ONLINE", float64(online), "")
	p.gauge("hexarch_pool_size_bytes", "Raw capacity of the online disks", float64(poolSize), "")
	p.gauge("hexarch_pool_free_bytes", "Free bytes across the online disks", float64(poolFree), "")
	p.gauge("hexarch_pool_used_bytes", "Used bytes across the online disks", float64(poolSize-poolFree), "")

	// ---- work: jobs, alerts, throughput
	p.counter("hexarch_write_bytes_total", "Bytes written to archive disks since start", float64(a.BytesIn.Load()), "")
	p.counter("hexarch_read_bytes_total", "Bytes read from archive disks since start", float64(a.BytesOut.Load()), "")
	jobStates := map[string]float64{"queued": 0, "running": 0, "done": 0, "failed": 0, "canceled": 0}
	if rows, err := a.DB.Query(`SELECT state, count(*) FROM jobs GROUP BY state`); err == nil {
		for rows.Next() {
			var st string
			var n float64
			if rows.Scan(&st, &n) != nil {
				continue
			}
			jobStates[st] = n
		}
		rows.Close()
	}
	for _, st := range []string{"queued", "running", "done", "failed", "canceled"} {
		p.gauge("hexarch_jobs", "Jobs in each state", jobStates[st], fmt.Sprintf(`{state=%q}`, st))
	}
	var jobErrors int64
	var oldestQueued int64
	a.DB.QueryRow(`SELECT COALESCE(SUM(errors),0) FROM jobs`).Scan(&jobErrors)
	a.DB.QueryRow(`SELECT COALESCE(MIN(created),0) FROM jobs WHERE state='queued'`).Scan(&oldestQueued)
	p.counter("hexarch_job_errors_total", "File errors reported by all jobs", float64(jobErrors), "")
	if oldestQueued > 0 {
		p.gauge("hexarch_jobs_queued_oldest_seconds", "Age of the oldest queued job", time.Since(time.Unix(oldestQueued, 0)).Seconds(), "")
	} else {
		p.gauge("hexarch_jobs_queued_oldest_seconds", "Age of the oldest queued job", 0, "")
	}
	var alertsOpen int
	a.DB.QueryRow(`SELECT count(*) FROM alerts WHERE state='open'`).Scan(&alertsOpen)
	p.gauge("hexarch_alerts_open", "Open alerts", float64(alertsOpen), "")
	if rows, err := a.DB.Query(`SELECT level, state, count(*) FROM alerts GROUP BY level, state`); err == nil {
		for rows.Next() {
			var lvl, st string
			var n int
			if rows.Scan(&lvl, &st, &n) != nil {
				continue
			}
			p.gauge("hexarch_alerts", "Alerts by level and state", float64(n), fmt.Sprintf(`{level=%q,state=%q}`, lvl, st))
		}
		rows.Close()
	}

	// ---- the log pipeline: lines stored per level, so a log source that stops is visible
	levels := map[string]float64{"INFO": 0, "WARNING": 0, "CRITICAL": 0}
	if rows, err := a.DB.Query(`SELECT level, count(*) FROM logs GROUP BY level`); err == nil {
		for rows.Next() {
			var lvl string
			var n float64
			if rows.Scan(&lvl, &n) != nil {
				continue
			}
			levels[lvl] = n
		}
		rows.Close()
	}
	p.family("hexarch_log_lines", "gauge", "Log lines stored in the catalog, per level")
	for _, lvl := range []string{"INFO", "WARNING", "CRITICAL"} {
		p.sample("hexarch_log_lines", levels[lvl], fmt.Sprintf(`{level=%q}`, lvl))
	}

	// ---- ingest endpoints
	enabled := 0
	for _, e := range a.Cfg.Ingest {
		if e.Enabled {
			enabled++
		}
	}
	p.gauge("hexarch_ingest_endpoints_enabled", "Ingest endpoints switched on", float64(enabled), "")

	// ---- the host this runs on
	h := a.HostStats()
	p.gauge("hexarch_users", "User accounts", float64(users), "")
	p.gauge("hexarch_host_load1", "Host 1 minute load", h.Load1, "")
	p.gauge("hexarch_host_memory_available_bytes", "Host memory available", float64(h.MemAvailMB)*1048576, "")
	p.gauge("hexarch_host_memory_total_bytes", "Host memory total", float64(h.MemTotalMB)*1048576, "")
	for k, v := range h.Temps {
		p.gauge("hexarch_host_temp_celsius", "Host temperature sensors in degrees Celsius", v, fmt.Sprintf(`{sensor=%q}`, k))
	}
	ts := a.TimeStatus()
	p.gauge("hexarch_clock_offset_seconds", "Offset of this server clock against the reference (0 when unknown)", ts.OffsetSec, "")
	return p.b.String()
}

func boolf(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

var _ = io.Discard
var _ sync.Mutex

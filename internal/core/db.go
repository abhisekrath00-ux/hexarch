package core

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT);
CREATE TABLE IF NOT EXISTS settings(k TEXT PRIMARY KEY, v TEXT);
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE COLLATE NOCASE, full_name TEXT DEFAULT '', pass_hash TEXT,
  role TEXT NOT NULL DEFAULT 'standard', must_change INTEGER DEFAULT 1, failed INTEGER DEFAULT 0,
  locked_until INTEGER DEFAULT 0, disabled INTEGER DEFAULT 0, created INTEGER, last_login INTEGER DEFAULT 0, email TEXT DEFAULT '');
CREATE TABLE IF NOT EXISTS roles(name TEXT PRIMARY KEY, description TEXT DEFAULT '', perms TEXT DEFAULT '', builtin INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS sessions(token TEXT PRIMARY KEY, user_id INTEGER, expires INTEGER, ip TEXT, created INTEGER, last_seen INTEGER);
CREATE TABLE IF NOT EXISTS api_tokens(id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER, name TEXT, token_hash TEXT UNIQUE, created INTEGER, last_used INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS grants(user_id INTEGER, project TEXT, level TEXT, PRIMARY KEY(user_id, project));
CREATE TABLE IF NOT EXISTS disks(
  disk_id TEXT PRIMARY KEY, serial TEXT DEFAULT '', model TEXT DEFAULT '', size_bytes INTEGER DEFAULT 0, free_bytes INTEGER DEFAULT 0,
  mount_path TEXT, enclosure TEXT DEFAULT '', bay INTEGER DEFAULT 0, role TEXT DEFAULT 'free', set_id TEXT DEFAULT '',
  state TEXT DEFAULT 'ONLINE', state_since INTEGER, first_seen INTEGER, last_seen INTEGER, temp_c REAL DEFAULT 0,
  power_on_hours INTEGER DEFAULT 0, smart_status TEXT DEFAULT '', smart_json TEXT DEFAULT '', label TEXT DEFAULT '', sas_address TEXT DEFAULT '',
  error_count INTEGER DEFAULT 0, notes TEXT DEFAULT '', retired INTEGER DEFAULT 0, locate_until INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS sets(
  set_id TEXT PRIMARY KEY, profile TEXT NOT NULL, state TEXT DEFAULT 'HEALTHY', created INTEGER, label TEXT DEFAULT '',
  last_scrub INTEGER DEFAULT 0, service_mode INTEGER DEFAULT 0, color TEXT DEFAULT '');
CREATE TABLE IF NOT EXISTS files(
  rid INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT UNIQUE, logical TEXT, set_id TEXT, relpath TEXT, name TEXT, orig_name TEXT,
  project TEXT, doctype TEXT, ext TEXT, size INTEGER, plain_size INTEGER, sha256 TEXT, plain_sha256 TEXT, mime TEXT DEFAULT '',
  acq_date TEXT, upload_ts INTEGER, uploaded_by TEXT, device TEXT DEFAULT '', point TEXT DEFAULT '', event_no TEXT DEFAULT '',
  description TEXT DEFAULT '', tags TEXT DEFAULT '', enc INTEGER DEFAULT 0, version INTEGER DEFAULT 1, is_current INTEGER DEFAULT 1,
  dup_of TEXT DEFAULT '', deleted INTEGER DEFAULT 0, deleted_at INTEGER DEFAULT 0, meta TEXT DEFAULT '{}', seq INTEGER DEFAULT 0,
  state TEXT DEFAULT 'OK', source TEXT DEFAULT 'web');
CREATE INDEX IF NOT EXISTS idx_files_proj ON files(project, doctype, acq_date);
CREATE INDEX IF NOT EXISTS idx_files_hash ON files(sha256);
CREATE INDEX IF NOT EXISTS idx_files_set ON files(set_id, relpath);
CREATE INDEX IF NOT EXISTS idx_files_logical ON files(logical, is_current);
CREATE INDEX IF NOT EXISTS idx_files_upload ON files(upload_ts);
CREATE INDEX IF NOT EXISTS idx_files_name ON files(name COLLATE NOCASE);
CREATE TABLE IF NOT EXISTS file_copies(file_id TEXT, disk_id TEXT, role TEXT, state TEXT DEFAULT 'ok', verified_at INTEGER DEFAULT 0, PRIMARY KEY(file_id, disk_id));
CREATE INDEX IF NOT EXISTS idx_copies_disk ON file_copies(disk_id, state);
CREATE TABLE IF NOT EXISTS file_tags(file_id TEXT, tag TEXT, PRIMARY KEY(file_id, tag));
CREATE INDEX IF NOT EXISTS idx_tags_tag ON file_tags(tag);
CREATE VIRTUAL TABLE IF NOT EXISTS files_fts USING fts5(name, tags, description, content, project, device, tokenize='unicode61 remove_diacritics 2');
CREATE TABLE IF NOT EXISTS trgm(tri TEXT, rid INTEGER);
CREATE INDEX IF NOT EXISTS idx_trgm ON trgm(tri);
CREATE INDEX IF NOT EXISTS idx_trgm_rid ON trgm(rid);
CREATE TABLE IF NOT EXISTS policies(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, priority INTEGER DEFAULT 100, project TEXT DEFAULT '', doctype TEXT DEFAULT '', tag TEXT DEFAULT '', ext TEXT DEFAULT '', endpoint TEXT DEFAULT '', profile TEXT DEFAULT 'P1', encrypt INTEGER DEFAULT 0, template TEXT DEFAULT '', enabled INTEGER DEFAULT 1);
CREATE TABLE IF NOT EXISTS templates(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, pattern TEXT, is_default INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS folders(path TEXT PRIMARY KEY, created INTEGER, created_by TEXT);
CREATE TABLE IF NOT EXISTS alerts(
  id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER, level TEXT, kind TEXT, subject TEXT, message TEXT, what_to_do TEXT DEFAULT '',
  state TEXT DEFAULT 'open', ack_by TEXT DEFAULT '', ack_at INTEGER DEFAULT 0, note TEXT DEFAULT '', last_notified INTEGER DEFAULT 0,
  notify_count INTEGER DEFAULT 0, dedupe TEXT DEFAULT '', cleared_at INTEGER DEFAULT 0, escalated INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_alerts_state ON alerts(state, level);
CREATE INDEX IF NOT EXISTS idx_alerts_dedupe ON alerts(dedupe, state);
CREATE TABLE IF NOT EXISTS audit(id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER, user TEXT, ip TEXT, action TEXT, object TEXT, result TEXT, detail TEXT, prev_hash TEXT, hash TEXT);
CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit(ts);
CREATE TABLE IF NOT EXISTS jobs(id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT, set_id TEXT DEFAULT '', target_disk TEXT DEFAULT '', source_disk TEXT DEFAULT '',
  state TEXT DEFAULT 'queued', total_files INTEGER DEFAULT 0, files_done INTEGER DEFAULT 0, total_bytes INTEGER DEFAULT 0, bytes_done INTEGER DEFAULT 0,
  errors INTEGER DEFAULT 0, params TEXT DEFAULT '{}', report TEXT DEFAULT '', created INTEGER, started INTEGER DEFAULT 0, finished INTEGER DEFAULT 0, message TEXT DEFAULT '', created_by TEXT DEFAULT '');
CREATE TABLE IF NOT EXISTS token_scopes(token_id INTEGER PRIMARY KEY, scope TEXT DEFAULT 'full', expires INTEGER DEFAULT 0, projects TEXT DEFAULT '');
CREATE TABLE IF NOT EXISTS delete_requests(id INTEGER PRIMARY KEY AUTOINCREMENT, file_id TEXT, name TEXT, project TEXT, requested_by TEXT, reason TEXT, requested_at INTEGER,
  state TEXT DEFAULT 'pending', approved_by TEXT DEFAULT '', approve_note TEXT DEFAULT '', approved_at INTEGER DEFAULT 0, executed_by TEXT DEFAULT '', executed_at INTEGER DEFAULT 0,
  closed_by TEXT DEFAULT '', closed_note TEXT DEFAULT '');
CREATE INDEX IF NOT EXISTS idx_delreq_state ON delete_requests(state);
CREATE TABLE IF NOT EXISTS webhooks(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, url TEXT, secret TEXT, events TEXT DEFAULT '*', enabled INTEGER DEFAULT 1, created INTEGER,
  last_at INTEGER DEFAULT 0, last_status TEXT DEFAULT '', failures INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS bitlocker_keys(disk_id TEXT PRIMARY KEY, sealed TEXT, created INTEGER, note TEXT DEFAULT '');
CREATE TABLE IF NOT EXISTS saved_searches(id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER, name TEXT, query TEXT, created INTEGER);
CREATE TABLE IF NOT EXISTS recent_searches(user_id INTEGER, q TEXT, ts INTEGER);
CREATE TABLE IF NOT EXISTS orphans(path TEXT, disk_id TEXT, size INTEGER, found INTEGER, state TEXT DEFAULT 'new', PRIMARY KEY(path, disk_id));
CREATE TABLE IF NOT EXISTS logs(id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER, level TEXT, src TEXT DEFAULT '', msg TEXT);
CREATE INDEX IF NOT EXISTS idx_logs_ts ON logs(ts);
CREATE TABLE IF NOT EXISTS metrics(ts INTEGER, k TEXT, v REAL);
CREATE INDEX IF NOT EXISTS idx_metrics ON metrics(k, ts);
CREATE TABLE IF NOT EXISTS ingest_creds(endpoint TEXT, user TEXT, pass_hash TEXT, project TEXT DEFAULT '', PRIMARY KEY(endpoint, user));
`

// DB wraps the catalog database. The catalog runs on PostgreSQL (default for
// multi-user installs) or on an embedded SQLite file (small single-server installs).
// All SQL in the application is written once in SQLite style; for PostgreSQL the
// statements are translated by dialect.go.
type DB struct {
	*sql.DB
	Path string
	PG   bool
	// Replica is true when PostgreSQL is a hot standby (pg_is_in_recovery): the catalog is
	// read-only until ha_promote_command promotes it at takeover.
	Replica bool

	qc        *qcache
	cacheOnce sync.Once
}

// OpenDB opens the catalog. A value starting with postgres:// or postgresql:// selects
// PostgreSQL; anything else is the path of a SQLite file.
func OpenDB(dsn string) (*DB, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return openPG(dsn)
	}
	path := dsn
	dsn = "file:" + path + "?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(8)
	if _, err := d.Exec(schema); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &DB{DB: d, Path: path}, nil
}

func (d *DB) GetMeta(k string) string {
	var v string
	d.QueryRow(`SELECT v FROM meta WHERE k=?`, k).Scan(&v)
	return v
}
func (d *DB) SetMeta(k, v string) {
	d.Exec(`INSERT INTO meta(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
}
func (d *DB) MetaInt(k string) int64 { n, _ := strconv.ParseInt(d.GetMeta(k), 10, 64); return n }

// NextSeq returns a catalog-wide monotonic sequence number (also written to manifests).
func (d *DB) NextSeq() int64 {
	if d.PG {
		var n int64
		if err := d.QueryRow(`INSERT INTO meta(k,v) VALUES('seq','1') ON CONFLICT(k) DO UPDATE SET v=(meta.v::bigint+1)::text RETURNING v`).Scan(&n); err != nil {
			return time.Now().UnixNano()
		}
		return n
	}
	tx, err := d.Begin()
	if err != nil {
		return time.Now().UnixNano()
	}
	defer tx.Rollback()
	var v string
	tx.QueryRow(`SELECT v FROM meta WHERE k='seq'`).Scan(&v)
	n, _ := strconv.ParseInt(v, 10, 64)
	n++
	tx.Exec(`INSERT INTO meta(k,v) VALUES('seq',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, strconv.FormatInt(n, 10))
	tx.Commit()
	return n
}

// Settings --------------------------------------------------------------

// Defaults for every setting (documented in docs/OPERATIONS.md).
var Defaults = map[string]string{
	"default_profile":                "P1",
	"placement_mode":                 "balance", // balance | fill-first | project
	"auto_spare":                     "true",
	"skip_degraded_for_new_writes":   "true",
	"rebuild_rate_business_pct":      "50",
	"rebuild_rate_off_pct":           "100",
	"rebuild_max_mbps":               "150",
	"business_hours":                 "08:00-18:00",
	"degraded_emergency_after_hours": "72",
	"ack_policy_1_2":                 "2",
	"web_min_tls":                    "1.3",
	"ingest_min_tls":                 "1.2",
	"encryption_mode":                "M0",
	"encryption_suite":               "aes256gcm",
	"pull_guard_rejoin_minutes":      "10",
	"missing_grace_seconds":          "600",
	"fill_limit_pct":                 "90",
	"verify_after_write":             "true",
	"verify_on_read":                 "false",
	"scrub_interval_days":            "90",
	"trash_days":                     "30",
	"versions_keep":                  "0",
	"session_timeout_min":            "30",
	"lockout_failures":               "5",
	"lockout_minutes":                "15",
	"password_min_length":            "10",
	"temp_warn_c":                    "50",
	"temp_crit_c":                    "58",
	"smart_pending_crit":             "50",
	"smart_poll_seconds":             "300",
	"health_poll_seconds":            "10",
	"filesystem_policy":              "ntfs",
	"max_path_len":                   "240",
	"log_retention_days":             "90",
	"metrics_retention_days":         "30",
	"host_poll_seconds":              "30",
	"host_temp_warn_c":               "75",
	"host_temp_crit_c":               "90",
	"shutdown_command":               "systemctl poweroff",
	"network_config":                 "",
	"time_mode":                      "host",
	"ntp_servers":                    "",
	"ntp_server_enabled":             "false",
	"wizard_done":                    "false",
	"wizard_skipped":                 "",
	"ha_vip_cidr":                    "",
	"ha_vip_iface":                   "",
	"ha_peer_url":                    "",
	"ha_auto_takeover":               "false",
	"ha_peer_failures":               "3",
	"ntp_server_listen":              ":123",
	"time_drift_warn_ms":             "1000",
	"time_drift_crit_ms":             "60000",
	"free_warn_pct":                  "15",
	"alert_repeat_minutes":           "15",
	"alert_escalate_minutes":         "60",
	"smtp_host":                      "",
	"smtp_port":                      "25",
	"smtp_from":                      "hexarch@localhost",
	"smtp_to":                        "",
	"smtp_to_escalation":             "",
	"syslog_addr":                    "",
	"snmp_trap_addr":                 "",
	"snmp_community":                 "public",
	"webhook_url":                    "",
	"sms_command":                    "",
	"duplicate_policy":               "flag",
	"hot_folder_stable_seconds":      "5",
	"catalog_backup_hours":           "6",
	"catalog_backup_keep":            "20",
	"catalog_backup_copies":          "2",
	"ha_mode":                        "manual",
	"ha_fence_command":               "",
	"ha_mount_command":               "",
	"ha_promote_command":             "",
	"ha_umount_command":              "",
	"ha_require_fence":               "true",
	"ha_sync_seconds":                "30",
	"org_name":                       "HexArch Archive",
	"backup_target":                  "",
	"backup_enabled":                 "false",
	"backup_interval_hours":          "24",
	"ftp_plain_allowed":              "false",
	"search_engine":                  "auto",
	"opensearch_url":                 "",
	"opensearch_user":                "",
	"opensearch_password":            "",
	"delete_approval_hours":          "24",
	"trash_auto_purge":               "false",
	"proxy_images":                   "true",
	"proxy_video":                    "true",
	"proxy_audio":                    "true",
	"proxy_height":                   "480",
	"ffmpeg_path":                    "",
	"max_upload_gb":                  "0",
	"staging_dir":                    "",
	"upload_expire_hours":            "72",
	"proxy_max_gb":                   "20",
	"spare_on_predictive":            "true",
	"allow_p0":                       "false",
	"folder_template":                "{project}/{doctype}/{yyyy}/{mm}/{dd}/{device}",
	"over_temp_shutdown":             "true",
	"stop_ingest_on_critical_full":   "true",
}

func (d *DB) Setting(k string) string {
	var v string
	if err := d.QueryRow(`SELECT v FROM settings WHERE k=?`, k).Scan(&v); err == nil {
		return v
	}
	return Defaults[k]
}
func (d *DB) SettingInt(k string) int { n, _ := strconv.Atoi(d.Setting(k)); return n }
func (d *DB) SettingBool(k string) bool {
	v := strings.ToLower(d.Setting(k))
	return v == "true" || v == "1" || v == "yes" || v == "on"
}
func (d *DB) SetSetting(k, v string) error {
	if _, ok := Defaults[k]; !ok {
		return fmt.Errorf("unknown setting %q", k)
	}
	_, err := d.Exec(`INSERT INTO settings(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}
func (d *DB) AllSettings() map[string]string {
	out := map[string]string{}
	for k, v := range Defaults {
		out[k] = v
	}
	rows, err := d.Query(`SELECT k,v FROM settings`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var k, v string
			rows.Scan(&k, &v)
			out[k] = v
		}
	}
	return out
}

func now() int64 { return time.Now().Unix() }

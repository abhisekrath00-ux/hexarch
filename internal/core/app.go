// Package core contains the HexArch engine: disks, replica sets, catalog,
// rebuild, scrub, health, alerts, audit, users, failover.
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexmon/hexarch/internal/crypto"
)

// Version is set at build time with -ldflags.
var Version = "1.23.0"

var ErrStandby = errors.New("this node is in standby: disks are offline here. Take over first (HA page)")
var ErrFrozen = errors.New("writes are frozen")

type Enclosure struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Bays int    `json:"bays"`
	Cols int    `json:"cols"`
	// SGDevice is the SCSI generic device used by sg_ses, e.g. /dev/sg3. Empty = no SES.
	SGDevice string `json:"sg_device"`
}

type IngestEndpoint struct {
	Name     string `json:"name"`
	Port     int    `json:"port"`
	Project  string `json:"project"`
	Template string `json:"template"`
	Enabled  bool   `json:"enabled"`
	Bind     string `json:"bind"`
	// Protocol is "sftp" (default) or "ftps" (explicit FTP over TLS, AUTH TLS).
	Protocol string `json:"protocol"`
	// PasvMin/PasvMax limit the FTPS passive data ports (open them in the firewall).
	PasvMin int `json:"pasv_min"`
	PasvMax int `json:"pasv_max"`
	// PublicIP is announced in PASV replies when the server is behind NAT.
	PublicIP string `json:"public_ip"`
}

// haSetting reads a node-local override (config node_settings) first, then the shared
// settings table. With a replicated catalog the table is identical on both nodes, so every
// HA hook that differs per node must come from the config there.
func (a *App) haSetting(k string) string {
	if a.Cfg.NodeSettings != nil {
		if v, ok := a.Cfg.NodeSettings[k]; ok {
			return v
		}
	}
	return a.DB.Setting(k)
}

// Config is the static node configuration (/etc/hexarch/config.json).
type Config struct {
	NodeID             string           `json:"node_id"`
	Role               string           `json:"role"` // active | standby
	DataDir            string           `json:"data_dir"`
	DatabaseURL        string           `json:"database_url"` // postgres://... PostgreSQL is the standard catalog
	Database           string           `json:"database"`     // "sqlite" = explicit opt-in to the embedded SQLite file (tiny installs only)
	Listen             string           `json:"listen"`
	DiskGlobs          []string         `json:"disk_globs"`
	AllowNonMountpoint bool             `json:"allow_non_mountpoint"`
	HotFolder          string           `json:"hot_folder"`
	BayRegex           string           `json:"bay_regex"`
	Enclosures         []Enclosure      `json:"enclosures"`
	Ingest             []IngestEndpoint `json:"ingest"`
	SimulateSMART      bool             `json:"simulate_smart"`
	PeerToken          string           `json:"peer_token"`
	// NodeSettings overrides shared catalog settings for THIS node only. Needed for the HA
	// hooks (mount, umount, fence, promote, VIP, peer) when PostgreSQL streaming replication
	// makes the settings table identical on both nodes.
	NodeSettings map[string]string `json:"node_settings"`
	PublicHost   string            `json:"public_host"`
	NoTLS        bool              `json:"no_tls"` // development and tests only
	Lab          bool              `json:"lab"`
	Array        ArrayCfg          `json:"array"`
	BuildGoOS    string            `json:"-"`
}

func (c *Config) Defaults() {
	if c.NodeID == "" {
		h, _ := os.Hostname()
		c.NodeID = h
	}
	if c.Role == "" {
		c.Role = "active"
	}
	if c.DataDir == "" {
		c.DataDir = "/var/lib/hexarch"
	}
	if c.Listen == "" {
		c.Listen = ":8443"
	}
	if len(c.Ingest) == 0 {
		for i := 1; i <= 4; i++ {
			c.Ingest = append(c.Ingest, IngestEndpoint{Name: fmt.Sprintf("ingest-%d", i), Port: 2220 + i, Project: fmt.Sprintf("Ingest%d", i), Enabled: false})
		}
	}
	if len(c.Enclosures) == 0 {
		c.Enclosures = []Enclosure{{ID: "E1", Name: "Exos X 5U84", Bays: 84, Cols: 14}}
	}
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Tolerate a UTF-8 byte-order mark: Windows PowerShell 5.1 writes one with
	// `Set-Content -Encoding UTF8`, and a hand-edited config may carry one too.
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		hint := ""
		if strings.Contains(err.Error(), "disk_globs") {
			hint = ` (disk_globs must be a JSON array, for example ["C:\\archive\\bay*"]; a single value written as a string does not load)`
		}
		return nil, fmt.Errorf("config %s: %w%s", path, err, hint)
	}
	c.Defaults()
	return &c, nil
}

func (c *Config) Save(path string) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	os.MkdirAll(filepath.Dir(path), 0o755)
	return WriteFileAtomic(path, b, 0o640)
}

// App is the running engine.
type App struct {
	// memSessions holds login sessions while the catalog is a read-only replica
	// (DB.Replica): an operator can still sign in on the standby to watch it.
	memSessions sync.Map
	// memAlertNotify records the last notification time per alert dedupe key while
	// the catalog is a read-only replica, where alerts cannot persist (they log
	// and notify only). Guarded by alertMu.
	memAlertNotify map[string]int64

	px  proxyState
	Cfg *Config
	DB  *DB
	os  osState

	mu           sync.RWMutex
	dk           []byte
	keyring      *crypto.Keyring
	writesFrozen string
	ha           haState

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	jobMu    sync.Mutex
	jobStops map[int64]context.CancelFunc
	urgent   atomic.Bool

	diskLocks    sync.Map // disk_id -> *diskStat
	rr           atomic.Uint64
	BytesIn      atomic.Int64
	BytesOut     atomic.Int64
	auditMu      sync.Mutex
	alertMu      sync.Mutex
	writeMu      sync.Mutex
	Notifier     Notifier
	Log          *log.Logger
	StartedAt    time.Time
	ConfigPath   string
	activeWrites atomic.Int64
	metaCache    sync.Map // disk root -> cachedMeta
	permCache    sync.Map // role name -> permission set
	tstate       timeState
	netMu        sync.Mutex
	netPending   *NetConfig
	netDeadline  time.Time
	netTimer     *time.Timer
}

type diskStat struct {
	mu      sync.Mutex
	errors  int
	lastErr time.Time
}

func New(cfg *Config) (*App, error) {
	cfg.Defaults()
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, err
	}
	dsn := cfg.DatabaseURL
	if dsn == "" {
		dsn = os.Getenv("HEXARCH_DATABASE_URL")
	}
	if dsn == "" {
		if cfg.Database != "sqlite" && os.Getenv("HEXARCH_DATABASE") != "sqlite" && !cfg.Lab && !testing.Testing() {
			return nil, fmt.Errorf("no catalog database configured: set database_url (PostgreSQL) or, for a tiny install, \"database\": \"sqlite\"")
		}
		dsn = filepath.Join(cfg.DataDir, "catalog.db")
	}
	db, err := OpenDB(dsn)
	if err != nil {
		return nil, err
	}
	a := &App{Cfg: cfg, DB: db, jobStops: map[int64]context.CancelFunc{}, memAlertNotify: map[string]int64{}, Log: log.New(os.Stderr, "[hexarch] ", log.LstdFlags), StartedAt: time.Now()}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.Notifier = &defaultNotifier{app: a}
	a.loadKeyring()
	a.initHA()
	if db.Replica {
		// replicated standby: catalog is read-only until takeover; seeding arrives via the WAL
		a.ha.Mode = "standby"
		a.ha.Message = "This node's catalog is a read-only replica of the active server. It becomes writable at takeover (ha_promote_command)."
	} else {
		a.seedDefaults()
		a.resumeTakenOverRole()
	}
	return a, nil
}

func (a *App) Close() {
	a.cancel()
	a.wg.Wait()
	a.DB.Close()
}

func (a *App) Epoch() int64 { return a.DB.MetaInt("epoch") }

func (a *App) IsStandby() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.ha.Mode != "active"
}

func (a *App) Frozen() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.writesFrozen
}

func (a *App) Freeze(reason string) {
	a.mu.Lock()
	a.writesFrozen = reason
	a.mu.Unlock()
}
func (a *App) Unfreeze() {
	a.mu.Lock()
	a.writesFrozen = ""
	a.mu.Unlock()
}

// Go runs fn as a tracked background goroutine.
func (a *App) Go(fn func(ctx context.Context)) {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				a.Log.Printf("background panic: %v", r)
			}
		}()
		fn(a.ctx)
	}()
}

func (a *App) seedDefaults() {
	a.seedRoles()
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM templates`).Scan(&n)
	if n == 0 {
		a.DB.Exec(`INSERT INTO templates(name,pattern,is_default) VALUES('Default','{project}/{doctype}/{yyyy}/{mm}/{dd}/{device}',1)`)
		a.DB.Exec(`INSERT INTO templates(name,pattern,is_default) VALUES('By event','{project}/{doctype}/{meta:event}/{yyyy}-{mm}-{dd}',0)`)
	}
	if a.DB.GetMeta("created") == "" {
		a.DB.SetMeta("created", fmt.Sprint(now()))
		a.DB.SetMeta("install_id", NewID())
	}
	if a.DB.GetMeta("epoch") == "" {
		a.DB.SetMeta("epoch", "1")
	}
}

// Start launches all background workers. Call after New.
func (a *App) Start() {
	// Mount first: checkForeign can only see foreign-owned disks when they are
	// mounted, and a boot-active node must not run with another server's disks.
	a.maybeMountAtBoot()
	a.checkForeign()
	a.recoverOnStart()
	a.Go(a.healthLoop)
	a.Go(a.alertLoop)
	a.Go(a.maintenanceLoop)
	a.Go(a.jobRunner)
	a.Go(a.haLoop)
	a.Go(a.vipLoop)
	a.Go(a.hotFolderLoop)
	a.Go(a.hostLoop)
	a.Go(a.timeLoop)
	a.startLogStore()
	a.backupLoop()
	a.Go(a.proxyLoop)
}

// recoverOnStart clears stale temp files and resumes interrupted jobs.
func (a *App) recoverOnStart() {
	a.DB.Exec(`UPDATE jobs SET state='queued', message='resumed after restart' WHERE state='running'`)
	if a.IsStandby() {
		return
	}
	for _, d := range a.ListDisks(false) {
		tmp := filepath.Join(d.MountPath, "_ARCHIVE", "tmp")
		if ents, err := os.ReadDir(tmp); err == nil {
			for _, e := range ents {
				os.RemoveAll(filepath.Join(tmp, e.Name()))
			}
		}
	}
}

func (a *App) keyringJSON() []byte {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.keyring == nil {
		return nil
	}
	return a.keyring.JSON()
}

func (a *App) copyDecryptTool(root string) {
	if a.Cfg.BuildGoOS == "" {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		// copy the running binary as the free offline decrypt tool: `hexarch decrypt ...`
		if b, err := os.ReadFile(exe); err == nil && len(b) < 200<<20 {
			name := "hexarch-decrypt"
			if filepath.Ext(exe) == ".exe" {
				name += ".exe"
			}
			dst := filepath.Join(root, "_ARCHIVE", "tools", name)
			if _, err := os.Stat(dst); err != nil {
				WriteFileAtomic(dst, b, 0o755)
			}
		}
	}
}

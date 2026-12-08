package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// minimalApp builds a stopped App (no background workers) with the given role.
func minimalApp(t *testing.T, role string) *App {
	t.Helper()
	root := t.TempDir()
	cfg := &Config{
		NodeID:    "test1",
		Role:      role,
		DataDir:   filepath.Join(root, "data"),
		DiskGlobs: []string{filepath.Join(root, "disks", "bay*")},
		PeerToken: "tok",
	}
	dbURL, dbDone := TestDatabase()
	cfg.DatabaseURL = dbURL
	t.Cleanup(dbDone)
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

func writeModeFile(t *testing.T, a *App, mode string, epoch int64) {
	t.Helper()
	b, _ := json.Marshal(haModeFile{Mode: mode, Epoch: epoch})
	if err := os.WriteFile(a.haModePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func peerSrv(t *testing.T, mode string) *httptest.Server {
	t.Helper()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-HexArch-Peer") != "tok" {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"peer_status": PeerStatus{NodeID: "peer", Mode: mode, Epoch: 5}}) //nolint:errcheck
	}))
	t.Cleanup(s.Close)
	return s
}

func TestTakeoverAndReleasePersistMode(t *testing.T) {
	a := minimalApp(t, "standby")
	a.writeHAMode("active")
	b, err := os.ReadFile(a.haModePath())
	if err != nil {
		t.Fatal(err)
	}
	var m haModeFile
	if json.Unmarshal(b, &m) != nil || m.Mode != "active" || m.Epoch != a.Epoch() {
		t.Fatalf("mode file: %+v", m)
	}
	a.writeHAMode("standby")
	b, _ = os.ReadFile(a.haModePath())
	json.Unmarshal(b, &m) //nolint:errcheck
	if m.Mode != "standby" {
		t.Fatalf("mode file: %+v", m)
	}
}

func TestResumeTakenOverRole(t *testing.T) {
	epoch := int64(7)

	t.Run("peer standby -> resume active", func(t *testing.T) {
		a := minimalApp(t, "standby")
		a.DB.SetMeta("epoch", "7")
		a.Cfg.NodeSettings = map[string]string{"ha_peer_url": peerSrv(t, "standby").URL}
		writeModeFile(t, a, "active", epoch)
		a.resumeTakenOverRole()
		if a.IsStandby() {
			t.Fatal("should have resumed active")
		}
	})

	t.Run("peer active -> stay standby", func(t *testing.T) {
		a := minimalApp(t, "standby")
		a.DB.SetMeta("epoch", "7")
		a.Cfg.NodeSettings = map[string]string{"ha_peer_url": peerSrv(t, "active").URL}
		writeModeFile(t, a, "active", epoch)
		a.resumeTakenOverRole()
		if !a.IsStandby() {
			t.Fatal("peer is active; must stay standby")
		}
	})

	t.Run("peer unreachable -> stay standby with alert", func(t *testing.T) {
		a := minimalApp(t, "standby")
		a.DB.SetMeta("epoch", "7")
		a.Cfg.NodeSettings = map[string]string{"ha_peer_url": "https://127.0.0.1:1"}
		writeModeFile(t, a, "active", epoch)
		a.resumeTakenOverRole()
		if !a.IsStandby() {
			t.Fatal("unreachable peer; must stay standby")
		}
	})

	t.Run("epoch moved on -> stay standby", func(t *testing.T) {
		a := minimalApp(t, "standby")
		a.DB.SetMeta("epoch", "9") // someone took over after us
		a.Cfg.NodeSettings = map[string]string{"ha_peer_url": peerSrv(t, "standby").URL}
		writeModeFile(t, a, "active", epoch)
		a.resumeTakenOverRole()
		if !a.IsStandby() {
			t.Fatal("epoch advanced; must stay standby")
		}
	})

	t.Run("released node stays standby", func(t *testing.T) {
		a := minimalApp(t, "standby")
		a.DB.SetMeta("epoch", "7")
		a.Cfg.NodeSettings = map[string]string{"ha_peer_url": peerSrv(t, "standby").URL}
		writeModeFile(t, a, "standby", epoch)
		a.resumeTakenOverRole()
		if !a.IsStandby() {
			t.Fatal("released node must stay standby")
		}
	})

	t.Run("config-active node untouched", func(t *testing.T) {
		a := minimalApp(t, "active")
		a.DB.SetMeta("epoch", "7")
		writeModeFile(t, a, "active", epoch)
		a.resumeTakenOverRole()
		if a.IsStandby() {
			t.Fatal("config-active node must stay active")
		}
	})
}

func TestReprobeReplicaSQLiteNoop(t *testing.T) {
	a := minimalApp(t, "standby")
	if a.ReprobeReplica() {
		t.Fatal("sqlite app must never report replica")
	}
}

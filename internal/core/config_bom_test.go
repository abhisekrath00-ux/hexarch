package core

import (
	"os"
	"path/filepath"
	"testing"
)

// A config file written by Windows PowerShell 5.1 starts with a UTF-8 byte-order mark.
// That must not stop the service from starting (it did in v1.22.6).
func TestLoadConfigWithByteOrderMark(t *testing.T) {
	dir := t.TempDir()
	body := `{"node_id":"win1","role":"active","data_dir":"` + filepath.ToSlash(dir) + `/data","database":"sqlite","listen":":8443"}`
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, append([]byte{0xEF, 0xBB, 0xBF}, []byte(body)...), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("a config with a byte-order mark must load: %v", err)
	}
	if cfg.NodeID != "win1" || cfg.Database != "sqlite" {
		t.Fatalf("config parsed wrongly: %+v", cfg)
	}
}

// A plain config still loads, and a broken one still fails clearly.
func TestLoadConfigPlainAndBroken(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	os.WriteFile(good, []byte(`{"node_id":"n1","database":"sqlite"}`), 0o644)
	if _, err := LoadConfig(good); err != nil {
		t.Fatalf("plain config must load: %v", err)
	}
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"node_id":`), 0o644)
	if _, err := LoadConfig(bad); err == nil {
		t.Fatal("a broken config must be refused")
	}
}

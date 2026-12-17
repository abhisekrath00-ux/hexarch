package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The service log must be created next to the config, and rotate once it grows.
func TestOpenServiceLog(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	os.WriteFile(cfg, []byte("{}"), 0o644)

	f := openServiceLog(cfg)
	if f == nil {
		t.Fatal("openServiceLog returned nil")
	}
	f.WriteString("hello from the service\n")
	f.Close()

	path := filepath.Join(dir, "logs", "hexarch.log")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("log file not created: %v", err)
	}
	if !strings.Contains(string(b), "hello from the service") {
		t.Fatalf("log content missing: %q", b)
	}

	// rotate: a file over 10 MB is moved aside on the next open
	big := make([]byte, 10<<20+1)
	os.WriteFile(path, big, 0o644)
	f2 := openServiceLog(cfg)
	if f2 == nil {
		t.Fatal("openServiceLog returned nil on rotation")
	}
	f2.Close()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotated file missing: %v", err)
	}
	st, _ := os.Stat(path)
	if st.Size() > 1<<20 {
		t.Fatalf("fresh log should be small, is %d bytes", st.Size())
	}
}

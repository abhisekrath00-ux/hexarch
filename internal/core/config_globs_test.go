package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A config where disk_globs is a single string (what Windows PowerShell writes for one
// -Disks value) must fail with an error that names the fix.
func TestLoadConfigStringGlobsHint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := `{"node_id":"win","database":"sqlite","disk_globs":"C:\\hx-archive\\bay*"}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfig(path)
	if err == nil {
		t.Fatal("a string disk_globs must be refused")
	}
	if !strings.Contains(err.Error(), "disk_globs must be a JSON array") {
		t.Fatalf("error does not explain the fix: %v", err)
	}
	// and the array form loads
	ok := filepath.Join(dir, "ok.json")
	os.WriteFile(ok, []byte(`{"node_id":"win","database":"sqlite","disk_globs":["C:\\hx-archive\\bay*"]}`), 0o644)
	if _, err := LoadConfig(ok); err != nil {
		t.Fatalf("array form must load: %v", err)
	}
}

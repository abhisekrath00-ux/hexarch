package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSESFaultLEDFollowsDiskState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake sg_ses shell script")
	}
	bin := t.TempDir()
	logf := filepath.Join(bin, "calls.log")
	os.WriteFile(filepath.Join(bin, "sg_ses"), []byte("#!/bin/sh\necho \"$@\" >> \""+logf+"\"\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := newTestApp(t, 2)
	defer a.Close()
	a.Cfg.Enclosures[0].SGDevice = "/dev/sg-test"
	id := a.ListDisks(false)[0].DiskID
	a.setDiskState(id, "SUSPECT")
	a.setDiskState(id, "SUSPECT") // no state change, no extra call
	a.setDiskState(id, "ONLINE")
	b, err := os.ReadFile(logf)
	if err != nil {
		t.Fatal("sg_ses was never called:", err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "--index=0 --set=fault /dev/sg-test") || !strings.Contains(lines[1], "--index=0 --clear=fault /dev/sg-test") {
		t.Fatalf("sg_ses calls: %q", lines)
	}
}

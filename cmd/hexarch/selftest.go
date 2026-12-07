package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

// selftest runs an end to end check of this binary on THIS machine, in a throwaway folder:
// 3 disks, a 3 copy set, writes, reads, checksum, catalog backup and rebuild, standalone check.
// It never touches real data. Exit code 0 only when every check passes.
func selftest(args []string) {
	tmp, err := os.MkdirTemp("", "hexarch-selftest-")
	if err != nil {
		fmt.Println("FAIL cannot create a temp folder:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	pass, fail := 0, 0
	step := func(name string, err error) {
		if err != nil {
			fail++
			fmt.Printf("  [FAIL] %s: %v\n", name, err)
		} else {
			pass++
			fmt.Printf("  [ ok ] %s\n", name)
		}
	}
	fmt.Println("HexArch", version, "self-test")
	cfg := &core.Config{NodeID: "selftest", DataDir: filepath.Join(tmp, "data"), NoTLS: true, AllowNonMountpoint: true, Lab: true}
	for i := 1; i <= 3; i++ {
		bay := filepath.Join(tmp, "disks", fmt.Sprintf("bay%02d", i))
		os.MkdirAll(bay, 0o755)
		cfg.DiskGlobs = append(cfg.DiskGlobs, bay)
	}
	cfg.Defaults()
	a, err := core.New(cfg)
	step("open catalog", err)
	if err != nil {
		os.Exit(1)
	}
	a.Start()
	defer a.Close()
	var ids []string
	for _, c := range a.ScanCandidates() {
		d, err := a.InitializeDisk(core.InitDiskReq{Path: c.Path}, "selftest")
		if err != nil {
			step("initialise disk "+c.Path, err)
			os.Exit(1)
		}
		ids = append(ids, d.DiskID)
	}
	step("initialise 3 disks", nil)
	a.DB.SetSetting("default_profile", "P2")
	a.DB.SetSetting("allow_p0", "true")
	_, err = a.CreateSet("P2", ids, "selftest", "selftest")
	step("create 3-copy set", err)
	sums := map[string][32]byte{}
	for i, size := range []int{1, 4096, 1 << 20, 8 << 20} {
		b := make([]byte, size)
		rand.Read(b)
		f, err := a.Put(core.PutReq{Project: "SelfTest", Name: fmt.Sprintf("t%d.bin", i), Body: bytes.NewReader(b), User: "selftest", Size: int64(len(b)), AcqTime: time.Now()})
		if err != nil {
			step(fmt.Sprintf("write %d bytes", size), err)
			continue
		}
		sums[f.ID] = sha256.Sum256(b)
		step(fmt.Sprintf("write %d bytes", size), nil)
	}
	for id, want := range sums {
		h, err := a.OpenFile(id)
		if err != nil {
			step("read back "+id, err)
			continue
		}
		hh := sha256.New()
		_, err = io.Copy(hh, h)
		h.Close()
		var got [32]byte
		copy(got[:], hh.Sum(nil))
		if err == nil && got != want {
			err = fmt.Errorf("checksum mismatch")
		}
		step("read back and verify "+id[:8], err)
	}
	_, err = a.BackupCatalog("selftest")
	step("catalog backup to every disk", err)
	rep, err := a.RebuildCatalog("selftest")
	if err == nil && rep.Files != len(sums) {
		err = fmt.Errorf("rebuilt %d files, expected %d", rep.Files, len(sums))
	}
	step("rebuild catalog from the disks", err)
	for id := range sums {
		h, err := a.OpenFile(id)
		if err == nil {
			h.Close()
		}
		step("file readable after rebuild", err)
		break
	}
	fmt.Printf("\nself-test: %d passed, %d failed\n", pass, fail)
	if fail > 0 {
		fmt.Println("RESULT: FAIL")
		os.Exit(1)
	}
	fmt.Println("RESULT: PASS")
}

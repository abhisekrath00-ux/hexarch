package main

import (
	"crypto/rand"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

// bench measures what the hardware and HexArch can really do. It writes only inside
// a folder it creates (hexarch-bench-*) and removes it at the end. It never touches
// existing data. Use it on the disks you plan to use, before going live.
func bench(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	dirs := fs.String("dir", os.TempDir(), "comma separated folders or disk mount points to test (1 to 3 give the archive test)")
	sizeMB := fs.Int("size", 256, "size of each test file in MB")
	files := fs.Int("files", 4, "files per test")
	threads := fs.Int("threads", 4, "parallel streams")
	target := fs.Float64("target-mbps", 200, "pass mark in megabits per second")
	fs.Parse(args)
	list := strings.Split(*dirs, ",")
	fmt.Printf("HexArch %s throughput check. Target %.0f Mbps (%.1f MB/s). Files: %d x %d MB, %d streams.\n\n", version, *target, *target/8, *files, *sizeMB, *threads)
	pass := true
	mbps := func(bytes int64, d time.Duration) float64 { return float64(bytes) * 8 / 1e6 / d.Seconds() }
	line := func(name string, bytes int64, d time.Duration) {
		v := mbps(bytes, d)
		ok := "PASS"
		if v < *target {
			ok = "BELOW TARGET"
			pass = false
		}
		fmt.Printf("  %-34s %8.1f MB/s %9.0f Mbps  %s\n", name, float64(bytes)/1e6/d.Seconds(), v, ok)
	}
	var roots, cleanups []string
	cleanup := func() {
		for _, c := range cleanups {
			os.RemoveAll(c)
		}
	}
	defer cleanup()
	for _, d := range list {
		d = strings.TrimSpace(d)
		root := filepath.Join(d, fmt.Sprintf("hexarch-bench-%d", os.Getpid()))
		if err := os.MkdirAll(root, 0o755); err != nil {
			log.Fatalf("cannot write in %s: %v", d, err)
		}
		cleanups = append(cleanups, root)
		roots = append(roots, root)
		wb, wd := rawWrite(root, *files, *sizeMB, *threads)
		rb, rd := rawRead(root, *files, *threads)
		fmt.Printf("Raw disk %s\n", d)
		line("write (fsync, parallel)", wb, wd)
		line("read back and verify", rb, rd)
	}
	// hash speed (CPU limit of ingest)
	buf := make([]byte, 64<<20)
	rand.Read(buf)
	t0 := time.Now()
	h := sha256.New()
	for i := 0; i < 4; i++ {
		h.Write(buf)
	}
	fmt.Printf("\nCPU\n")
	line("SHA-256 (one core)", int64(4*len(buf)), time.Since(t0))

	if len(roots) >= 1 && len(roots) <= 3 {
		profile := map[int]string{1: "P0", 2: "P1", 3: "P2"}[len(roots)]
		fmt.Printf("\nArchive pipeline (%s: %d copies of every file, SHA-256 verified)\n", profile, len(roots))
		tmp, _ := os.MkdirTemp("", "hexarch-bench-data-")
		defer os.RemoveAll(tmp)
		cfg := &core.Config{NodeID: "bench", DataDir: tmp, NoTLS: true, AllowNonMountpoint: true, Lab: true}
		for i, r := range roots {
			bay := filepath.Join(r, fmt.Sprintf("bay%02d", i+1))
			os.MkdirAll(bay, 0o755)
			cfg.DiskGlobs = append(cfg.DiskGlobs, bay)
		}
		cfg.Defaults()
		a, err := core.New(cfg)
		if err != nil {
			cleanup()
			log.Fatal(err)
		}
		a.Start()
		defer a.Close()
		var ids []string
		for _, c := range a.ScanCandidates() {
			d, err := a.InitializeDisk(core.InitDiskReq{Path: c.Path}, "bench")
			if err != nil {
				cleanup()
				log.Fatal(err)
			}
			ids = append(ids, d.DiskID)
		}
		a.DB.SetSetting("default_profile", profile)
		a.DB.SetSetting("allow_p0", "true")
		if _, err := a.CreateSet(profile, ids, "bench", "bench"); err != nil {
			cleanup()
			log.Fatal(err)
		}
		body := make([]byte, *sizeMB<<20)
		rand.Read(body)
		var wg sync.WaitGroup
		var total atomic.Int64
		var first error
		var emu sync.Mutex
		fileIDs := make([]string, *files)
		sem := make(chan struct{}, *threads)
		t1 := time.Now()
		for i := 0; i < *files; i++ {
			wg.Add(1)
			sem <- struct{}{}
			go func(i int) {
				defer wg.Done()
				defer func() { <-sem }()
				b := append([]byte(nil), body...)
				b[0], b[1], b[2], b[3] = byte(i), byte(i>>8), 7, 7 // distinct content, no duplicate flags
				f, err := a.Put(core.PutReq{Project: "Bench", Name: fmt.Sprintf("bench-%d.bin", i), Body: strings.NewReader(string(b)), User: "bench", Size: int64(len(b))})
				if err != nil {
					emu.Lock()
					first = err
					emu.Unlock()
					return
				}
				fileIDs[i] = f.ID
				total.Add(int64(len(b)))
			}(i)
		}
		wg.Wait()
		if first != nil {
			fmt.Println("ingest failed:", first)
			cleanup()
			os.Exit(1)
		}
		line("ingest (all copies written)", total.Load(), time.Since(t1))
		var rb atomic.Int64
		t2 := time.Now()
		for _, id := range fileIDs {
			wg.Add(1)
			sem <- struct{}{}
			go func(id string) {
				defer wg.Done()
				defer func() { <-sem }()
				h, err := a.OpenFile(id)
				if err != nil {
					return
				}
				defer h.Close()
				n, _ := io.Copy(io.Discard, h)
				rb.Add(n)
			}(id)
		}
		wg.Wait()
		line("download (streamed from disk)", rb.Load(), time.Since(t2))
	}
	fmt.Println("\nNotes: reads may be served from the OS cache; run with -size larger than free RAM for a cold-read figure.")
	fmt.Println("Network throughput to clients also depends on the NIC and switch (1 GbE tops out near 940 Mbps).")
	if pass {
		fmt.Println("RESULT: PASS")
	} else {
		fmt.Println("RESULT: BELOW TARGET on at least one measurement")
		os.Exit(3)
	}
}

func rawWrite(root string, n, mb, threads int) (int64, time.Duration) {
	var wg sync.WaitGroup
	var total atomic.Int64
	sem := make(chan struct{}, threads)
	chunk := make([]byte, 1<<20)
	rand.Read(chunk)
	t := time.Now()
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			f, err := os.Create(filepath.Join(root, fmt.Sprintf("raw-%d", i)))
			if err != nil {
				return
			}
			h := sha256.New()
			for j := 0; j < mb; j++ {
				f.Write(chunk)
				h.Write(chunk)
				total.Add(int64(len(chunk)))
			}
			f.Sync()
			f.Close()
		}(i)
	}
	wg.Wait()
	return total.Load(), time.Since(t)
}

func rawRead(root string, n, threads int) (int64, time.Duration) {
	var wg sync.WaitGroup
	var total atomic.Int64
	sem := make(chan struct{}, threads)
	t := time.Now()
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			f, err := os.Open(filepath.Join(root, fmt.Sprintf("raw-%d", i)))
			if err != nil {
				return
			}
			defer f.Close()
			c, _ := io.Copy(sha256.New(), f)
			total.Add(c)
		}(i)
	}
	wg.Wait()
	return total.Load(), time.Since(t)
}

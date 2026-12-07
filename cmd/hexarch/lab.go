package main

import (
	"bytes"
	"crypto/rand"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/hexmon/hexarch/internal/api"
	"github.com/hexmon/hexarch/internal/core"
	"github.com/hexmon/hexarch/web"
)

// lab runs a self-contained demo: simulated disks in a temp folder, sample
// data, one set degraded. For development, screenshots and trying the UI.
func lab(args []string) {
	fs := flag.NewFlagSet("lab", flag.ExitOnError)
	dir := fs.String("dir", filepath.Join(os.TempDir(), "hexarch-lab"), "lab folder")
	addr := fs.String("listen", "127.0.0.1:8080", "listen address (plain HTTP)")
	fresh := fs.Bool("fresh", true, "wipe the lab folder first")
	empty := fs.Bool("empty", false, "do not seed users, disks or files (to test first-run setup)")
	fs.Parse(args)
	if *fresh {
		os.RemoveAll(*dir)
	}
	cfg := &core.Config{NodeID: "lab-node", DataDir: filepath.Join(*dir, "data"), Listen: *addr, NoTLS: true, AllowNonMountpoint: true, Lab: true, SimulateSMART: true,
		DiskGlobs: []string{filepath.Join(*dir, "disks", "bay*")}, HotFolder: filepath.Join(*dir, "hot")}
	cfg.Defaults()
	for i := 1; i <= 12; i++ {
		os.MkdirAll(filepath.Join(*dir, "disks", fmt.Sprintf("bay%02d", i)), 0o755)
	}
	a, err := core.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	a.Start()
	defer a.Close()
	if a.UserCount() == 0 && !*empty {
		a.CreateUser("admin", "Lab Admin", "Lab-Passw0rd!2026", "admin", "", false)
		a.DB.SetSetting("org_name", "Hexmon Lab")
		for i, c := range a.ScanCandidates() {
			role := "free"
			if i >= 10 {
				role = "spare"
			}
			d, err := a.InitializeDisk(core.InitDiskReq{Path: c.Path, Role: role, Serial: fmt.Sprintf("LAB%05d", 1000+i)}, "admin")
			if err != nil {
				log.Fatal(err)
			}
			a.SetBay(d.DiskID, "E1", i+1, "admin")
		}
		ds := a.ListDisks(false)
		a.CreateSet("P1", []string{ds[0].DiskID, ds[1].DiskID}, "Survey A", "admin")
		a.CreateSet("P1", []string{ds[2].DiskID, ds[3].DiskID}, "Survey B", "admin")
		a.CreateSet("P2", []string{ds[4].DiskID, ds[5].DiskID, ds[6].DiskID}, "Critical records", "admin")
		for p, n := range map[string]int{"Survey-A": 14, "Survey-B": 9, "Records": 6} {
			for i := 0; i < n; i++ {
				var body []byte
				name := fmt.Sprintf("%s-%03d", p, i)
				if i%3 == 0 {
					img := image.NewRGBA(image.Rect(0, 0, 320, 200))
					for x := 0; x < 320; x++ {
						for y := 0; y < 200; y++ {
							img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(i * 20), 255})
						}
					}
					var b bytes.Buffer
					png.Encode(&b, img)
					body, name = b.Bytes(), name+".png"
				} else {
					body = make([]byte, 20000+i*7000)
					rand.Read(body)
					name += []string{".pdf", ".csv", ".log", ".zip"}[i%4]
				}
				a.Put(core.PutReq{Project: p, Name: name, Body: bytes.NewReader(body), User: "admin", Size: -1, Tags: []string{"lab", "demo"}, AcqTime: time.Now().Add(-time.Duration(i*20) * time.Hour)})
			}
		}
		a.PollSMARTNow()
		a.BackupCatalog("lab")
	}
	srv := api.New(a, web.FS(), version)
	log.Printf("HexArch lab: http://%s  login admin / Lab-Passw0rd!2026   (folder %s)", *addr, *dir)
	log.Fatal((&http.Server{Addr: *addr, Handler: srv.Handler()}).ListenAndServe())
}

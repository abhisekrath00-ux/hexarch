package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type SmartInfo struct {
	Passed    bool    `json:"passed"`
	TempC     float64 `json:"temp_c"`
	PowerOnH  int64   `json:"power_on_hours"`
	Realloc   int64   `json:"reallocated"`
	Pending   int64   `json:"pending"`
	Uncorrect int64   `json:"uncorrectable"`
	Source    string  `json:"source"`
}

// readSMART gets health data from smartctl (real hardware) or the lab simulator file.
func (a *App) readSMART(d *DiskRec) (*SmartInfo, error) {
	if ad := a.arrayAdapter(); ad != nil {
		x, err := a.arrayDriveFor(ad, d)
		if err != nil {
			return nil, err
		}
		return arrayToSmart(x, ad.Name()), nil
	}
	if a.Cfg.SimulateSMART {
		b, err := os.ReadFile(filepath.Join(d.MountPath, "_ARCHIVE", "sim_smart.json"))
		si := &SmartInfo{Passed: true, TempC: 34, PowerOnH: 1200, Source: "simulated"}
		if err == nil {
			json.Unmarshal(b, si)
			si.Source = "simulated"
		}
		return si, nil
	}
	dev := deviceFor(d.MountPath)
	if dev == "" {
		return nil, fmt.Errorf("cannot resolve block device for %s", d.MountPath)
	}
	out, err := exec.Command("smartctl", "-j", "-a", dev).Output()
	if len(out) == 0 {
		return nil, fmt.Errorf("smartctl: %v", err)
	}
	var raw struct {
		SmartStatus struct {
			Passed bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current float64 `json:"current"`
		} `json:"temperature"`
		PowerOn struct {
			Hours int64 `json:"hours"`
		} `json:"power_on_time"`
		Ata struct {
			Table []struct {
				ID  int `json:"id"`
				Raw struct {
					Value int64 `json:"value"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`

		ScsiGrown int64 `json:"scsi_grown_defect_list"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	si := &SmartInfo{Passed: raw.SmartStatus.Passed, TempC: raw.Temperature.Current, PowerOnH: raw.PowerOn.Hours, Source: "smartctl", Realloc: raw.ScsiGrown}
	for _, t := range raw.Ata.Table {
		switch t.ID {
		case 5:
			si.Realloc = t.Raw.Value
		case 197:
			si.Pending = t.Raw.Value
		case 198:
			si.Uncorrect = t.Raw.Value
		}
	}
	return si, nil
}

func deviceFor(mount string) string {
	out, err := exec.Command("findmnt", "-no", "SOURCE", "-T", mount).Output()
	if err != nil {
		return ""
	}
	dev := strings.TrimSpace(string(out))
	// strip partition number: /dev/sdb1 -> /dev/sdb, /dev/nvme0n1p1 -> /dev/nvme0n1
	if strings.Contains(dev, "nvme") {
		if i := strings.LastIndex(dev, "p"); i > 0 {
			return dev[:i]
		}
	}
	return strings.TrimRight(dev, "0123456789")
}

func (a *App) pollSMART() {
	every := int64(a.DB.SettingInt("smart_poll_seconds"))
	if now()-a.DB.MetaInt("last_smart") < every {
		return
	}
	a.DB.SetMeta("last_smart", fmt.Sprint(now()))
	a.PollSMARTNow()
}

// PollSMARTNow reads SMART for every disk and applies the alert rules.
func (a *App) PollSMARTNow() {
	warn := float64(a.DB.SettingInt("temp_warn_c"))
	crit := float64(a.DB.SettingInt("temp_crit_c"))
	pcrit := int64(a.DB.SettingInt("smart_pending_crit"))
	for _, d := range a.ListDisks(false) {
		if !diskReadable(d) {
			continue
		}
		si, err := a.readSMART(d)
		if err != nil {
			continue
		}
		b, _ := json.Marshal(si)
		status := "PASSED"
		if !si.Passed {
			status = "FAILING"
		}
		a.DB.Exec(`UPDATE disks SET temp_c=?, power_on_hours=?, smart_status=?, smart_json=? WHERE disk_id=?`, si.TempC, si.PowerOnH, status, string(b), d.DiskID)
		key := "smart." + d.DiskID
		bad := si.Realloc+si.Pending+si.Uncorrect >= pcrit || !si.Passed
		switch {
		case si.TempC >= crit:
			a.Alert("CRITICAL", "disk.temp", d.DiskID, fmt.Sprintf("Disk %s is at %.0f C (limit %.0f).", d.DiskID, si.TempC, crit), "Check fans and airflow of the JBOD immediately.", key+".temp")
		case si.TempC >= warn:
			a.Alert("WARNING", "disk.temp", d.DiskID, fmt.Sprintf("Disk %s is warm: %.0f C.", d.DiskID, si.TempC), "Check airflow.", key+".temp")
		default:
			a.ClearAlert(key + ".temp")
		}
		if bad {
			a.Alert("CRITICAL", "disk.smart", d.DiskID, fmt.Sprintf("Disk %s predicts failure: SMART %s, reallocated %d, pending %d, uncorrectable %d.", d.DiskID, status, si.Realloc, si.Pending, si.Uncorrect), "Copy it to a spare now (Disks > Copy to spare) and replace it.", key+".fail")
			if d.State == "ONLINE" {
				a.setDiskState(d.DiskID, "SUSPECT")
			}
			if a.DB.SettingBool("spare_on_predictive") && d.SetID != "" && a.DB.SettingBool("auto_spare") && !a.IsStandby() {
				for _, s := range a.ListDisks(false) {
					if s.Role == "spare" && s.State == "ONLINE" && s.SetID == "" && s.SizeBytes >= d.UsedBytes {
						a.PredictiveCopy(d.SetID, d.DiskID, s.DiskID, "system")
						break
					}
				}
			}
		} else {
			a.ClearAlert(key + ".fail")
			if d.State == "SUSPECT" {
				a.setDiskState(d.DiskID, "ONLINE")
			}
		}
	}
}

// Locate lights the locate LED of the disk's bay (sg_ses) or blinks its activity LED by reading it.
func (a *App) Locate(diskID string, secs int, user string) (string, error) {
	d, err := a.GetDisk(diskID)
	if err != nil {
		return "", err
	}
	if secs <= 0 || secs > 600 {
		secs = 60
	}
	until := time.Now().Add(time.Duration(secs) * time.Second).Unix()
	a.DB.Exec(`UPDATE disks SET locate_until=? WHERE disk_id=?`, until, diskID)
	a.Audit(user, "", "disk.locate", diskID, "ok", fmt.Sprint(secs))
	if ad := a.arrayAdapter(); ad != nil && d.Bay > 0 {
		if x, err := a.arrayDriveFor(ad, d); err == nil {
			if err := ad.Locate(x.Slot, true); err == nil {
				a.Go(func(ctx context.Context) {
					select {
					case <-ctx.Done():
					case <-time.After(time.Duration(secs) * time.Second):
					}
					ad.Locate(x.Slot, false)
				})
				return "locate LED lit via " + ad.Name(), nil
			}
		}
	}
	var enc *Enclosure
	for i := range a.Cfg.Enclosures {
		if a.Cfg.Enclosures[i].ID == d.Enclosure || (d.Enclosure == "" && i == 0) {
			enc = &a.Cfg.Enclosures[i]
		}
	}
	if enc != nil && enc.SGDevice != "" && d.Bay > 0 {
		if _, err := exec.LookPath("sg_ses"); err == nil {
			idx := fmt.Sprint(d.Bay - 1)
			if exec.Command("sg_ses", "--index="+idx, "--set=locate", enc.SGDevice).Run() == nil {
				a.Go(func(ctx context.Context) {
					select {
					case <-ctx.Done():
					case <-time.After(time.Duration(secs) * time.Second):
					}
					exec.Command("sg_ses", "--index="+idx, "--clear=locate", enc.SGDevice).Run()
				})
				return "locate LED lit via SES", nil
			}
		}
	}
	// fallback: activity blink, read the disk in a repeating pattern while everything else is idle
	a.Go(func(ctx context.Context) {
		end := time.Now().Add(time.Duration(secs) * time.Second)
		f, err := os.CreateTemp(filepath.Join(d.MountPath, "_ARCHIVE", "tmp"), "blink-*")
		if err != nil {
			return
		}
		defer os.Remove(f.Name())
		buf := make([]byte, 4<<20)
		f.Write(buf)
		f.Sync()
		for time.Now().Before(end) && ctx.Err() == nil {
			f.ReadAt(buf, 0)
			time.Sleep(400 * time.Millisecond)
		}
		f.Close()
	})
	return "no SES available: activity-blink fallback started", nil
}

// sesFaultLED lights the enclosure's per-bay fault LED when a disk turns SUSPECT and clears it
// when the disk returns ONLINE. Best effort: no sg_device, no sg_ses or no bay mapping means no-op.
func (a *App) sesFaultLED(diskID, state string) {
	op := ""
	switch state {
	case "SUSPECT":
		op = "--set=fault"
	case "ONLINE":
		op = "--clear=fault"
	default:
		return
	}
	d, err := a.GetDisk(diskID)
	if err != nil || d.Bay <= 0 {
		return
	}
	var enc *Enclosure
	for i := range a.Cfg.Enclosures {
		if a.Cfg.Enclosures[i].ID == d.Enclosure || (d.Enclosure == "" && i == 0) {
			enc = &a.Cfg.Enclosures[i]
		}
	}
	if enc == nil || enc.SGDevice == "" {
		return
	}
	if _, err := exec.LookPath("sg_ses"); err != nil {
		return
	}
	exec.Command("sg_ses", "--index="+fmt.Sprint(d.Bay-1), op, enc.SGDevice).Run()
}

// ClearLocate ends the locate indication.
func (a *App) ClearLocate(diskID string) {
	a.DB.Exec(`UPDATE disks SET locate_until=0 WHERE disk_id=?`, diskID)
}

// SetBay assigns a disk to an enclosure bay (manual map when SES cannot report it).
func (a *App) SetBay(diskID, encl string, bay int, user string) error {
	if bay < 0 {
		return fmt.Errorf("bad bay")
	}
	if bay > 0 {
		var other string
		if a.DB.QueryRow(`SELECT disk_id FROM disks WHERE enclosure=? AND bay=? AND disk_id!=? AND retired=0`, encl, bay, diskID).Scan(&other) == nil {
			return fmt.Errorf("bay %d is already assigned to %s", bay, other)
		}
	}
	a.DB.Exec(`UPDATE disks SET enclosure=?, bay=? WHERE disk_id=?`, encl, bay, diskID)
	a.Audit(user, "", "disk.bay", diskID, "ok", fmt.Sprintf("%s/%d", encl, bay))
	return nil
}

// LabelText is the content of the QR code and the printed label.
func (a *App) LabelText(d *DiskRec) string {
	return fmt.Sprintf("HEXARCH|%s|%s|%s", d.DiskID, d.Serial, d.SetRole)
}

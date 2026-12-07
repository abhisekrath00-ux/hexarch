package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// ArrayCfg configures an "array adapter": for controller based enclosures
// (for example Seagate Exos X 5U84) the server only sees volumes, so drive
// health, serials, bay positions and the locate LED come from the array's
// own management interface instead of smartctl and sg_ses.
type ArrayCfg struct {
	Type string `json:"type"` // "", "exos" (SSH CLI) or "sim" (JSON file, for the lab and tests)
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
	// Password is read from the HEXARCH_ARRAY_PASSWORD environment variable when empty.
	Password string `json:"password,omitempty"`
	// CLI command templates. Defaults match the Seagate Exos X CLI; check them against your firmware.
	ShowDisksCmd string `json:"show_disks_cmd,omitempty"`
	LocateOnCmd  string `json:"locate_on_cmd,omitempty"`  // {slot}
	LocateOffCmd string `json:"locate_off_cmd,omitempty"` // {slot}
	SimFile      string `json:"sim_file,omitempty"`
}

// ArrayDrive is one physical drive as reported by the array.
type ArrayDrive struct {
	Slot   string  `json:"slot"` // enclosure.slot as the array names it, e.g. 0.5
	Bay    int     `json:"bay"`  // 1-based bay number used by HexArch
	Serial string  `json:"serial"`
	Model  string  `json:"model"`
	Health string  `json:"health"` // OK, Degraded, Fault, Unknown
	TempC  float64 `json:"temp_c"`
	Usage  string  `json:"usage"` // AVAIL, VIRTUAL POOL, SPARE, FAILED, LEFTOVR ...
	SizeB  int64   `json:"size_bytes"`
}

type ArrayAdapter interface {
	Drives() ([]ArrayDrive, error)
	Locate(slot string, on bool) error
	Name() string
}

func (a *App) arrayAdapter() ArrayAdapter {
	c := a.Cfg.Array
	switch c.Type {
	case "exos":
		if c.ShowDisksCmd == "" {
			c.ShowDisksCmd = "show disks"
		}
		if c.LocateOnCmd == "" {
			c.LocateOnCmd = "set led disk {slot} enable"
		}
		if c.LocateOffCmd == "" {
			c.LocateOffCmd = "set led disk {slot} disable"
		}
		if c.Port == 0 {
			c.Port = 22
		}
		if c.Password == "" {
			c.Password = os.Getenv("HEXARCH_ARRAY_PASSWORD")
		}
		return &exosArray{c: c}
	case "sim":
		f := c.SimFile
		if f == "" {
			f = filepath.Join(a.Cfg.DataDir, "array-sim.json")
		}
		return &simArray{file: f}
	}
	return nil
}

// ---- simulator: a JSON file {"drives":[...],"led":{"0.5":true}} ----------------

type simArray struct{ file string }

func (s *simArray) Name() string { return "simulated array" }
func (s *simArray) read() (map[string]any, []ArrayDrive, error) {
	b, err := os.ReadFile(s.file)
	if err != nil {
		return nil, nil, err
	}
	var raw struct {
		Drives []ArrayDrive    `json:"drives"`
		LED    map[string]bool `json:"led"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, nil, err
	}
	return map[string]any{}, raw.Drives, nil
}
func (s *simArray) Drives() ([]ArrayDrive, error) { _, d, err := s.read(); return d, err }
func (s *simArray) Locate(slot string, on bool) error {
	b, err := os.ReadFile(s.file)
	if err != nil {
		return err
	}
	var raw map[string]any
	json.Unmarshal(b, &raw)
	led, _ := raw["led"].(map[string]any)
	if led == nil {
		led = map[string]any{}
	}
	led[slot] = on
	raw["led"] = led
	out, _ := json.MarshalIndent(raw, "", " ")
	return os.WriteFile(s.file, out, 0o644)
}

// ---- Seagate Exos X over SSH CLI ------------------------------------------------

type exosArray struct{ c ArrayCfg }

func (e *exosArray) Name() string { return "Seagate Exos CLI " + e.c.Host }

func (e *exosArray) run(cmd string) (string, error) {
	cfg := &ssh.ClientConfig{User: e.c.User, Auth: []ssh.AuthMethod{ssh.Password(e.c.Password)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 10 * time.Second}
	cl, err := ssh.Dial("tcp", fmt.Sprintf("%s:%d", e.c.Host, e.c.Port), cfg)
	if err != nil {
		return "", err
	}
	defer cl.Close()
	s, err := cl.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	var out bytes.Buffer
	s.Stdout, s.Stderr = &out, &out
	err = s.Run(cmd)
	return out.String(), err
}

func (e *exosArray) Locate(slot string, on bool) error {
	if !regexp.MustCompile(`^[0-9.]+$`).MatchString(slot) {
		return errors.New("bad slot")
	}
	t := e.c.LocateOffCmd
	if on {
		t = e.c.LocateOnCmd
	}
	out, err := e.run(strings.ReplaceAll(t, "{slot}", slot))
	if err != nil {
		return fmt.Errorf("array locate: %v: %s", err, strings.TrimSpace(out))
	}
	return nil
}

func (e *exosArray) Drives() ([]ArrayDrive, error) {
	out, err := e.run(e.c.ShowDisksCmd)
	if err != nil && out == "" {
		return nil, err
	}
	return parseExosDisks(out), nil
}

// parseExosDisks reads the table printed by "show disks": a header line,
// a dashed separator, then one row per drive. Columns are found by header
// name so extra columns do not break it. Unverified against real firmware.
func parseExosDisks(out string) []ArrayDrive {
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	var res []ArrayDrive
	var hdr []string
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if hdr == nil && strings.Contains(l, "Location") && strings.Contains(l, "Serial") {
			hdr = strings.Fields(l)
			continue
		}
		if hdr == nil || strings.HasPrefix(strings.TrimSpace(l), "-") || strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Fields(l)
		if len(f) < len(hdr) {
			continue
		}
		col := func(name string) string {
			for j, h := range hdr {
				if strings.EqualFold(h, name) && j < len(f) {
					return f[j]
				}
			}
			return ""
		}
		d := ArrayDrive{Slot: col("Location"), Serial: col("Serial"), Model: col("Model"), Usage: col("Usage"), Health: "Unknown"}
		switch strings.ToUpper(col("Health")) {
		case "OK":
			d.Health = "OK"
		case "DEGRADED":
			d.Health = "Degraded"
		case "FAULT", "FAILED":
			d.Health = "Fault"
		}
		if t, err := strconv.ParseFloat(strings.TrimSuffix(col("Temp"), "C"), 64); err == nil {
			d.TempC = t
		}
		if p := strings.Split(d.Slot, "."); len(p) == 2 {
			n, _ := strconv.Atoi(p[1])
			d.Bay = n + 1
		}
		if d.Slot != "" {
			res = append(res, d)
		}
	}
	return res
}

// arrayDriveFor finds the array's record for the bay a disk is assigned to.
func (a *App) arrayDriveFor(ad ArrayAdapter, d *DiskRec) (*ArrayDrive, error) {
	if d.Bay <= 0 {
		return nil, errors.New("disk has no bay assigned")
	}
	ds, err := ad.Drives()
	if err != nil {
		return nil, err
	}
	for i := range ds {
		if ds[i].Bay == d.Bay {
			return &ds[i], nil
		}
	}
	return nil, fmt.Errorf("array reports no drive in bay %d", d.Bay)
}

func arrayToSmart(x *ArrayDrive, src string) *SmartInfo {
	return &SmartInfo{Passed: x.Health == "OK" || x.Health == "Unknown", TempC: x.TempC, Source: src}
}

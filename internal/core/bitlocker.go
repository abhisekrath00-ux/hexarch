package core

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// BitLocker management. BitLocker is Windows disk encryption (AES-XTS, not post-quantum). HexArch drives the
// Windows tool manage-bde on a Windows host. On Linux it can only unlock an existing BitLocker volume
// (cryptsetup 2.3+ with --type bitlk) and read its status; it cannot turn BitLocker on or off there.
// Nothing here runs unless an admin presses a button and types the confirmation text.

var (
	bitlockerOS               = runtime.GOOS
	bitlockerRun              = runCommand
	bitlockerVolumeForTest    = ""
	recoveryRe                = regexp.MustCompile(`\d{6}(-\d{6}){7}`)
	ErrBitLockerUnsupportedOS = errors.New("BitLocker control needs a Windows host. On Linux HexArch can only unlock an existing BitLocker volume with cryptsetup")
)

func runCommand(stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	out, err := c.CombinedOutput()
	return string(out), err
}

// BitLockerDisk is the status of one disk.
type BitLockerDisk struct {
	DiskID     string `json:"disk_id"`
	Mount      string `json:"mount"`
	Volume     string `json:"volume"`
	State      string `json:"state"`   // protected, unprotected, locked, unknown, unsupported
	Percent    string `json:"percent"` // conversion progress text
	LiveSet    string `json:"live_set"`
	KeyEscrow  bool   `json:"key_escrowed"`
	Detail     string `json:"detail,omitempty"`
	CanEnable  bool   `json:"can_enable"`
	CanLock    bool   `json:"can_lock"`
	CanUnlock  bool   `json:"can_unlock"`
	CanImport  bool   `json:"can_import_key"`
	NeedsWarn  bool   `json:"lock_needs_warning"`
	Controller string `json:"controller"`
}

func (a *App) bitlockerVolume(d *DiskRec) string {
	if bitlockerVolumeForTest != "" {
		return bitlockerVolumeForTest
	}
	if bitlockerOS == "windows" {
		return filepath.VolumeName(d.MountPath)
	}
	return ""
}

func parseManageBdeStatus(out string) (state, pct string) {
	low := strings.ToLower(out)
	get := func(key string) string {
		for _, ln := range strings.Split(out, "\n") {
			l := strings.TrimSpace(ln)
			if strings.HasPrefix(strings.ToLower(l), strings.ToLower(key)) {
				if i := strings.Index(l, ":"); i >= 0 {
					return strings.TrimSpace(l[i+1:])
				}
			}
		}
		return ""
	}
	pct = get("Percentage Encrypted")
	lock := strings.ToLower(get("Lock Status"))
	prot := strings.ToLower(get("Protection Status"))
	conv := strings.ToLower(get("Conversion Status"))
	switch {
	case strings.Contains(lock, "locked") && !strings.Contains(lock, "unlocked"):
		state = "locked"
	case strings.Contains(prot, "protection on"):
		state = "protected"
	case strings.Contains(conv, "fully decrypted") || strings.Contains(prot, "protection off") && strings.Contains(conv, "decrypted"):
		state = "unprotected"
	case strings.Contains(conv, "encrypt"):
		state = "protected"
	case strings.Contains(low, "not a bitlocker") || strings.Contains(low, "error"):
		state = "unknown"
	default:
		state = "unknown"
	}
	return
}

// BitLockerStatus reports every online disk.
func (a *App) BitLockerStatus() map[string]any {
	stored := a.BitLockerStored()
	var rows []BitLockerDisk
	for _, d := range a.ListDisks(false) {
		r := BitLockerDisk{DiskID: d.DiskID, Mount: d.MountPath, State: "unknown", KeyEscrow: stored[d.DiskID], LiveSet: d.SetID}
		r.NeedsWarn = d.SetID != "" && (d.State == "ONLINE" || d.State == "REBUILDING")
		switch bitlockerOS {
		case "windows":
			r.Controller = "manage-bde"
			r.Volume = a.bitlockerVolume(d)
			if r.Volume == "" {
				r.State, r.Detail = "unsupported", "mount path has no drive letter"
				break
			}
			out, err := bitlockerRun("", "manage-bde", "-status", r.Volume)
			if err != nil && out == "" {
				r.Detail = err.Error()
				break
			}
			r.State, r.Percent = parseManageBdeStatus(out)
			r.CanEnable = r.State == "unprotected"
			r.CanLock = r.State == "protected"
			r.CanUnlock = r.State == "locked"
			r.CanImport = r.State == "protected"
		default:
			r.Controller = "cryptsetup"
			r.State, r.Detail = "unsupported", "Linux host: BitLocker can be unlocked (cryptsetup) but not turned on or off from here"
		}
		rows = append(rows, r)
	}
	return map[string]any{"os": bitlockerOS, "supported": bitlockerOS == "windows", "disks": rows, "note": a.bitlockerNote()}
}

func (a *App) bitlockerNote() string {
	if bitlockerOS == "windows" {
		return "Runs manage-bde on this server. Enabling creates a recovery password and stores it here sealed by the key ring. Needs an elevated service account. Not tested on real Windows in the lab."
	}
	return "This host is not Windows. BitLocker status and enable/lock are only available when HexArch runs on Windows. On Linux, an existing BitLocker volume can be unlocked with cryptsetup (--type bitlk) or dislocker before HexArch uses it; HexArch cannot turn BitLocker on there."
}

type BitLockerReq struct {
	Confirm string `json:"confirm"`
	AckLive bool   `json:"ack_live_set"`
}

func (a *App) bitlockerPrep(diskID string) (*DiskRec, string, error) {
	if bitlockerOS != "windows" {
		return nil, "", ErrBitLockerUnsupportedOS
	}
	d, err := a.GetDisk(diskID)
	if err != nil || d == nil {
		return nil, "", errors.New("unknown disk")
	}
	v := a.bitlockerVolume(d)
	if v == "" {
		return nil, "", errors.New("this disk has no drive letter")
	}
	return d, v, nil
}

// BitLockerEnable turns BitLocker on for a data disk and escrows the recovery password. The key ring must be unlocked.
func (a *App) BitLockerEnable(diskID string, req BitLockerReq, user string) error {
	d, v, err := a.bitlockerPrep(diskID)
	if err != nil {
		return err
	}
	if req.Confirm != "ENABLE "+diskID {
		return fmt.Errorf("type the confirmation text: ENABLE %s", diskID)
	}
	if _, _, err := a.dataKey(); err != nil {
		return errors.New("unlock the key ring first, so the recovery password can be stored safely before encrypting")
	}
	out, err := bitlockerRun("", "manage-bde", "-on", v, "-RecoveryPassword", "-UsedSpaceOnly")
	if err != nil && !recoveryRe.MatchString(out) {
		a.Audit(user, "", "bitlocker.enable", diskID, "fail", firstLine(out))
		return fmt.Errorf("manage-bde failed: %s", firstLine(out))
	}
	rp := recoveryRe.FindString(out)
	if rp == "" {
		// protector already exists or output differed: read it back
		o2, _ := bitlockerRun("", "manage-bde", "-protectors", "-get", v, "-type", "RecoveryPassword")
		rp = recoveryRe.FindString(o2)
	}
	if rp == "" {
		a.Alert("WARN", "bitlocker.noescrow", diskID, "BitLocker was turned on for "+diskID+" but no recovery password could be read. Run: manage-bde -protectors -get "+v, "Read the recovery password and store it on the Encryption page.", "bl-"+diskID)
		return errors.New("BitLocker was started but the recovery password could not be read; read it with manage-bde -protectors -get and store it here")
	}
	if err := a.StoreBitLockerKey(d.DiskID, rp, "created by HexArch when enabling BitLocker", user); err != nil {
		return err
	}
	a.Audit(user, "", "bitlocker.enable", diskID, "ok", "recovery password escrowed")
	return nil
}

// BitLockerImportKey reads the recovery password of an already protected volume and stores it.
func (a *App) BitLockerImportKey(diskID, user string) error {
	d, v, err := a.bitlockerPrep(diskID)
	if err != nil {
		return err
	}
	out, err := bitlockerRun("", "manage-bde", "-protectors", "-get", v, "-type", "RecoveryPassword")
	rp := recoveryRe.FindString(out)
	if rp == "" {
		return fmt.Errorf("no recovery password found: %s", firstLine(out))
	}
	if err := a.StoreBitLockerKey(d.DiskID, rp, "imported from the volume", user); err != nil {
		return err
	}
	a.Audit(user, "", "bitlocker.import", diskID, "ok", "")
	return nil
}

// BitLockerLock locks a disk. It is refused for a disk that belongs to a live set unless the admin acknowledges it.
func (a *App) BitLockerLock(diskID string, req BitLockerReq, user string) error {
	d, v, err := a.bitlockerPrep(diskID)
	if err != nil {
		return err
	}
	if req.Confirm != "LOCK "+diskID {
		return fmt.Errorf("type the confirmation text: LOCK %s", diskID)
	}
	if d.SetID != "" && (d.State == "ONLINE" || d.State == "REBUILDING") {
		if !req.AckLive {
			return fmt.Errorf("disk %s holds live data of set %s. Locking it takes this copy offline and the set becomes degraded. Tick the acknowledgement to continue", diskID, d.SetID)
		}
		if _, ok := a.BitLockerStored()[diskID]; !ok {
			return errors.New("refused: no recovery password is stored for this disk, so it could not be unlocked again from HexArch. Store the key first")
		}
	}
	out, err := bitlockerRun("", "manage-bde", "-lock", v, "-ForceDismount")
	if err != nil {
		a.Audit(user, "", "bitlocker.lock", diskID, "fail", firstLine(out))
		return fmt.Errorf("manage-bde failed: %s", firstLine(out))
	}
	a.Audit(user, "", "bitlocker.lock", diskID, "ok", "set="+d.SetID)
	a.Alert("WARN", "bitlocker.locked", diskID, "Disk "+diskID+" was locked with BitLocker by "+user+".", "Unlock it from the Encryption page when it is needed again.", "bl-lock-"+diskID)
	return nil
}

// BitLockerUnlock unlocks a disk with the escrowed recovery password.
func (a *App) BitLockerUnlock(diskID, user string) error {
	_, v, err := a.bitlockerPrep(diskID)
	if err != nil {
		return err
	}
	rp, err := a.RevealBitLockerKey(diskID, user)
	if err != nil {
		return err
	}
	out, err := bitlockerRun("", "manage-bde", "-unlock", v, "-RecoveryPassword", rp)
	if err != nil {
		a.Audit(user, "", "bitlocker.unlock", diskID, "fail", firstLine(out))
		return fmt.Errorf("manage-bde failed: %s", firstLine(out))
	}
	a.Audit(user, "", "bitlocker.unlock", diskID, "ok", "")
	a.ClearAlert("bitlocker.locked")
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i > 0 {
		s = s[:i]
	}
	if recoveryRe.MatchString(s) {
		s = recoveryRe.ReplaceAllString(s, "[recovery password hidden]")
	}
	return s
}

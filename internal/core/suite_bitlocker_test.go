package core

import (
	"strings"
	"testing"
)

func TestHybridSuiteWhileLocked(t *testing.T) {
	a, _ := twoDiskSet(t)
	a.InitKeyring("passphrase", "correct horse battery staple", 0, 0, "admin")
	if err := a.SetEncryptionSuite("hybrid-pqc", "admin"); err != nil {
		t.Fatal(err)
	}
	a.DB.SetSetting("encryption_mode", "M2")
	a.LockKeys("admin")
	// hybrid suites encrypt with public keys: uploads keep working while locked
	f := putStr(t, a, "Secret", "pq.txt", "post quantum secret")
	if !f.Enc {
		t.Fatal("not encrypted")
	}
	if h, err := a.OpenFile(f.ID); err == nil {
		b := make([]byte, 5)
		if _, err := h.Read(b); err == nil {
			t.Fatal("readable while locked")
		}
	}
	a.UnlockKeys([]string{"correct horse battery staple"}, "admin")
	if readAll(t, a, f.ID) != "post quantum secret" {
		t.Fatal("hybrid roundtrip")
	}
	// older suite files stay readable after switching suite; password change keeps PQC keys
	a.SetEncryptionSuite("xchacha20", "admin")
	g := putStr(t, a, "Secret", "xc.txt", "xchacha secret")
	if err := a.ChangePassphrase("correct horse battery staple", "second horse battery staple", "admin"); err != nil {
		t.Fatal(err)
	}
	a.LockKeys("admin")
	a.UnlockKeys([]string{"second horse battery staple"}, "admin")
	if readAll(t, a, f.ID) != "post quantum secret" || readAll(t, a, g.ID) != "xchacha secret" {
		t.Fatal("after password change")
	}
}

func TestBitLockerSafety(t *testing.T) {
	a, _ := twoDiskSet(t)
	disks := a.ListDisks(false)
	id := disks[0].DiskID
	// not Windows: refused with a clear message
	if err := a.BitLockerLock(id, BitLockerReq{Confirm: "LOCK " + id}, "admin"); err != ErrBitLockerUnsupportedOS {
		t.Fatalf("got %v", err)
	}
	st := a.BitLockerStatus()
	if st["supported"].(bool) {
		t.Fatal("supported on linux")
	}
	oldOS, oldRun := bitlockerOS, bitlockerRun
	defer func() { bitlockerOS, bitlockerRun = oldOS, oldRun }()
	bitlockerOS = "windows"
	bitlockerVolumeForTest = "E:"
	defer func() { bitlockerVolumeForTest = "" }()
	var cmds []string
	bitlockerRun = func(stdin, name string, args ...string) (string, error) {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		switch args[0] {
		case "-on":
			return "Recovery Password:\n 111111-222222-333333-444444-555555-666666-777777-888888\n", nil
		case "-lock":
			return "ok", nil
		}
		return "", nil
	}
	// wrong confirmation text
	if err := a.BitLockerLock(id, BitLockerReq{Confirm: "yes"}, "admin"); err == nil {
		t.Fatal("lock without confirmation")
	}
	// live set disk needs acknowledgement
	d, _ := a.GetDisk(id)
	if d.SetID != "" {
		if err := a.BitLockerLock(id, BitLockerReq{Confirm: "LOCK " + id}, "admin"); err == nil || !strings.Contains(err.Error(), "live data") {
			t.Fatalf("live set lock allowed: %v", err)
		}
		if err := a.BitLockerLock(id, BitLockerReq{Confirm: "LOCK " + id, AckLive: true}, "admin"); err == nil || !strings.Contains(err.Error(), "no recovery password") {
			t.Fatalf("lock without escrow allowed: %v", err)
		}
	}
	for _, c := range cmds {
		if strings.Contains(c, "-lock") {
			t.Fatal("lock command ran despite refusal: " + c)
		}
	}
	// enable needs unlocked key ring, then escrows the password
	if err := a.BitLockerEnable(id, BitLockerReq{Confirm: "ENABLE " + id}, "admin"); err == nil {
		t.Fatal("enable without key ring")
	}
	a.InitKeyring("passphrase", "correct horse battery staple", 0, 0, "admin")
	if err := a.BitLockerEnable(id, BitLockerReq{Confirm: "ENABLE " + id}, "admin"); err != nil {
		t.Fatal(err)
	}
	if !a.BitLockerStored()[id] {
		t.Fatal("recovery key not escrowed")
	}
	if k, _ := a.RevealBitLockerKey(id, "admin"); k != "111111-222222-333333-444444-555555-666666-777777-888888" {
		t.Fatal("wrong key stored")
	}
	// with escrow and acknowledgement, lock runs
	if err := a.BitLockerLock(id, BitLockerReq{Confirm: "LOCK " + id, AckLive: true}, "admin"); err != nil {
		t.Fatal(err)
	}
	// status parser
	s, p := parseManageBdeStatus("Conversion Status:    Fully Encrypted\n Percentage Encrypted: 100.0%\n Protection Status:    Protection On\n Lock Status:          Unlocked\n")
	if s != "protected" || p != "100.0%" {
		t.Fatal(s, p)
	}
	if s, _ := parseManageBdeStatus("Conversion Status:    Fully Decrypted\n Protection Status:    Protection Off\n Lock Status:          Unlocked\n"); s != "unprotected" {
		t.Fatal(s)
	}
	if s, _ := parseManageBdeStatus("Lock Status:          Locked\n"); s != "locked" {
		t.Fatal(s)
	}
}

package main

import "testing"

func TestSealOpen(t *testing.T) {
	priv := []byte("0123456789abcdef0123456789abcdef")
	s := seal(priv, "a long passphrase here")
	got, err := open(s, "a long passphrase here")
	if err != nil || string(got) != string(priv) {
		t.Fatalf("round trip failed: %v", err)
	}
	if _, err := open(s, "wrong passphrase!!"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	if _, err := open("HXKEY1:00:00:00", "x"); err == nil {
		t.Fatal("damaged file accepted")
	}
}

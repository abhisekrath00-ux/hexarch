package crypto

import "testing"

func TestRewrapPassphrase(t *testing.T) {
	kr, dk, err := NewPassphraseKeyring("first-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	nk, err := kr.RewrapPassphrase(dk, "second-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nk.Unlock([]string{"first-passphrase"}); err == nil {
		t.Fatal("old passphrase must stop working")
	}
	got, err := nk.Unlock([]string{"second-passphrase"})
	if err != nil || string(got) != string(dk) || nk.KeyID != kr.KeyID {
		t.Fatal("new passphrase must give the same data key and key id")
	}
	if _, err := kr.RewrapPassphrase(dk, "short"); err == nil {
		t.Fatal("short passphrase accepted")
	}
}

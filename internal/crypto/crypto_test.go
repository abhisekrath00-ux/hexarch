package crypto

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"
)

func TestRoundTripSizes(t *testing.T) {
	dk := make([]byte, 32)
	rand.Read(dk)
	var id [8]byte
	cs := 1 << DefaultLog
	for _, n := range []int{0, 1, 100, cs - 1, cs, cs + 1, 2 * cs, 2*cs + 17, 3*cs - 1} {
		src := make([]byte, n)
		rand.Read(src)
		var buf bytes.Buffer
		got, err := Encrypt(&buf, bytes.NewReader(src), id, dk)
		if err != nil || int(got) != n {
			t.Fatalf("n=%d enc err=%v got=%d", n, err, got)
		}
		r, err := NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()), dk)
		if err != nil {
			t.Fatalf("n=%d reader: %v", n, err)
		}
		if r.Size() != int64(n) {
			t.Fatalf("n=%d size=%d", n, r.Size())
		}
		out, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(out, src) {
			t.Fatalf("n=%d mismatch err=%v", n, err)
		}
		if n > 10 {
			r.Seek(int64(n/2), io.SeekStart)
			part := make([]byte, 5)
			io.ReadFull(r, part)
			if !bytes.Equal(part, src[n/2:n/2+5]) {
				t.Fatalf("n=%d seek mismatch", n)
			}
		}
	}
}

func TestTamperAndTruncate(t *testing.T) {
	dk := make([]byte, 32)
	rand.Read(dk)
	var id [8]byte
	src := make([]byte, 3*(1<<DefaultLog)+5)
	var buf bytes.Buffer
	Encrypt(&buf, bytes.NewReader(src), id, dk)
	b := buf.Bytes()
	b[HeaderSize+100] ^= 1
	r, _ := NewReader(bytes.NewReader(b), int64(len(b)), dk)
	if _, err := io.ReadAll(r); err == nil {
		t.Fatal("tamper not detected")
	}
	// truncate exactly one chunk: last-flag must fail
	var buf2 bytes.Buffer
	Encrypt(&buf2, bytes.NewReader(src), id, dk)
	tb := buf2.Bytes()[:HeaderSize+(1<<DefaultLog)+tagSize]
	r2, err := NewReader(bytes.NewReader(tb), int64(len(tb)), dk)
	if err == nil {
		if _, err := io.ReadAll(r2); err == nil {
			t.Fatal("truncation not detected")
		}
	}
	bad := make([]byte, 32)
	if _, err := NewReader(bytes.NewReader(buf2.Bytes()), int64(buf2.Len()), bad); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestKeyrings(t *testing.T) {
	kr, dk, err := NewPassphraseKeyring("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	got, err := kr.Unlock([]string{"correct horse battery"})
	if err != nil || !bytes.Equal(got, dk) {
		t.Fatal("passphrase unlock failed")
	}
	if _, err := kr.Unlock([]string{"wrong wrong wrong"}); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	kr2, dk2, shares, err := NewShamirKeyring(3, 5)
	if err != nil {
		t.Fatal(err)
	}
	got, err = kr2.Unlock([]string{shares[4], shares[1], shares[2]})
	if err != nil || !bytes.Equal(got, dk2) {
		t.Fatalf("shamir unlock failed: %v", err)
	}
	if _, err := kr2.Unlock(shares[:2]); err == nil {
		t.Fatal("2 of 3 shares accepted")
	}
	if g, err := kr2.Unlock([]string{shares[0], shares[1], shares[3]}); err != nil || !bytes.Equal(g, dk2) {
		t.Fatal("other combination failed")
	}
	// parse roundtrip + sealed small
	kr3, _ := ParseKeyring(kr.JSON())
	if kr3.KeyID != kr.KeyID {
		t.Fatal("parse")
	}
	s, _ := SealSmall(dk, []byte("123456-654321"))
	o, err := OpenSmall(dk, s)
	if err != nil || string(o) != "123456-654321" {
		t.Fatal("seal small")
	}
}

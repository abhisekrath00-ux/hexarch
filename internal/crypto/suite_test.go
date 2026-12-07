package crypto

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"
)

type ra struct{ *bytes.Reader }

func (r ra) ReadAt(p []byte, off int64) (int, error) { return r.Reader.ReadAt(p, off) }

func TestSuitesRoundTrip(t *testing.T) {
	_, dk, _ := NewPassphraseKeyring("a long passphrase")
	pq, err := NewPQCKeys(dk)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := pq.Priv(dk)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	rand.Read(id[:])
	for _, size := range []int{0, 1, 1 << 20, 3<<20 + 17} {
		data := make([]byte, size)
		rand.Read(data)
		for _, s := range []string{SuiteXChaCha, SuiteHybrid, SuiteHybridXC} {
			var buf bytes.Buffer
			var useDK []byte
			if !IsHybrid(s) {
				useDK = dk
			}
			// hybrid suites encrypt with the public keys only (no data key)
			if _, err := EncryptSuite(&buf, bytes.NewReader(data), s, id, useDK, pq); err != nil {
				t.Fatal(s, err)
			}
			enc := buf.Bytes()
			r, err := NewReaderKeys(ra{bytes.NewReader(enc)}, int64(len(enc)), dk, priv)
			if err != nil {
				t.Fatal(s, err)
			}
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s size %d: %v", s, size, err)
			}
			if size > 0 { // random access + tamper
				r.Seek(int64(size/2), io.SeekStart)
				b := make([]byte, 1)
				r.Read(b)
				if b[0] != data[size/2] {
					t.Fatal("seek")
				}
				bad := append([]byte{}, enc...)
				bad[len(bad)-1] ^= 1
				r2, _ := NewReaderKeys(ra{bytes.NewReader(bad)}, int64(len(bad)), dk, priv)
				if _, err := io.ReadAll(r2); err == nil {
					t.Fatal("tampered file accepted")
				}
			}
			// truncation
			if size > 2<<20 {
				cut := enc[:len(enc)-(1<<20)-16]
				r3, err := NewReaderKeys(ra{bytes.NewReader(cut)}, int64(len(cut)), dk, priv)
				if err == nil {
					if _, err := io.ReadAll(r3); err == nil {
						t.Fatal("truncation accepted")
					}
				}
			}
		}
	}
	// hybrid needs the private keys to read
	var buf bytes.Buffer
	EncryptSuite(&buf, bytes.NewReader([]byte("x")), SuiteHybrid, id, nil, pq)
	if _, err := NewReaderKeys(ra{bytes.NewReader(buf.Bytes())}, int64(buf.Len()), dk, nil); err == nil {
		t.Fatal("hybrid read without private keys")
	}
	// wrong data key cannot unseal the private keys
	_, dk2, _ := NewPassphraseKeyring("another long passphrase")
	if _, err := pq.Priv(dk2); err == nil {
		t.Fatal("wrong key unsealed pqc keys")
	}
}

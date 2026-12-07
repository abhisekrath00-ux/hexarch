package crypto

import (
	"bytes"
	"testing"
)

func FuzzParseHeader(f *testing.F) {
	f.Add([]byte("HXE1"))
	f.Add(make([]byte, 200))
	f.Fuzz(func(t *testing.T, b []byte) { ParseHeader(b) })
}

func FuzzReader(f *testing.F) {
	dk := bytes.Repeat([]byte{7}, 32)
	var buf bytes.Buffer
	Encrypt(&buf, bytes.NewReader([]byte("hello world")), [8]byte{1}, dk)
	f.Add(buf.Bytes())
	f.Add([]byte("garbage"))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewReader(bytes.NewReader(b), int64(len(b)), dk)
		if err != nil {
			return
		}
		p := make([]byte, 64)
		r.Read(p)
	})
}

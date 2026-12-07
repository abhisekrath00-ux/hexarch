package crypto

// Algorithm suites for encryption at rest (file format version 2).
//
//	aes256gcm        AES-256-GCM data encryption, file key wrapped under the data key (format version 1, the default)
//	xchacha20        XChaCha20-Poly1305 data encryption, file key wrapped under the data key
//	hybrid-pqc       AES-256-GCM data encryption, file key wrapped with X25519 + ML-KEM-768 (FIPS 203)
//	hybrid-pqc-xc    XChaCha20-Poly1305 data encryption, file key wrapped with X25519 + ML-KEM-768
//
// The hybrid wrap derives the key-encryption key from BOTH shared secrets with HKDF-SHA256, so the file stays
// safe unless an attacker breaks X25519 AND ML-KEM-768. Encrypting needs only the public keys, so uploads keep
// working while the key ring is locked. Decrypting needs the key ring unlocked.
// Symmetric encryption is already quantum-resistant at 256-bit keys (Grover gives 128-bit security); the
// post-quantum part protects the key wrapping.
//
// Version 2 header (big endian):
//
//	"HXAE" | 2 | chunkLog2 | suite | keyID(8) | noncePrefix(16) | wrapLen(2) | wrapped(wrapLen)

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	SuiteAESGCM   = "aes256gcm"
	SuiteXChaCha  = "xchacha20"
	SuiteHybrid   = "hybrid-pqc"
	SuiteHybridXC = "hybrid-pqc-xc"

	suiteIDXChaCha  = 2
	suiteIDHybrid   = 3
	suiteIDHybridXC = 4
	v2Fixed         = 4 + 1 + 1 + 1 + 8 + 16 + 2
)

var Suites = []string{SuiteAESGCM, SuiteXChaCha, SuiteHybrid, SuiteHybridXC}

func ValidSuite(s string) bool {
	for _, x := range Suites {
		if x == s {
			return true
		}
	}
	return false
}
func IsHybrid(s string) bool { return s == SuiteHybrid || s == SuiteHybridXC }

func suiteID(s string) (byte, error) {
	switch s {
	case SuiteXChaCha:
		return suiteIDXChaCha, nil
	case SuiteHybrid:
		return suiteIDHybrid, nil
	case SuiteHybridXC:
		return suiteIDHybridXC, nil
	}
	return 0, errors.New("unknown suite " + s)
}

// PQCKeys is the public part of the hybrid key pair plus the secret part sealed under the data key.
type PQCKeys struct {
	XPub   string `json:"x25519_pub"`
	KEMPub string `json:"mlkem768_pub"`
	Sealed string `json:"sealed_secret"`
}

// HybridPriv holds the unsealed secret keys.
type HybridPriv struct {
	X   *ecdh.PrivateKey
	KEM *mlkem.DecapsulationKey768
}

// NewPQCKeys makes a fresh hybrid key pair and seals the secret half with dk.
func NewPQCKeys(dk []byte) (*PQCKeys, error) {
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	kem, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, err
	}
	sec := append(append([]byte{}, x.Bytes()...), kem.Bytes()...)
	sealed, err := SealSmall(dk, sec)
	if err != nil {
		return nil, err
	}
	return &PQCKeys{XPub: hex.EncodeToString(x.PublicKey().Bytes()), KEMPub: hex.EncodeToString(kem.EncapsulationKey().Bytes()), Sealed: sealed}, nil
}

// Priv unseals the secret keys.
func (p *PQCKeys) Priv(dk []byte) (*HybridPriv, error) {
	if p == nil {
		return nil, errors.New("this key ring has no post-quantum keys")
	}
	sec, err := OpenSmall(dk, p.Sealed)
	if err != nil || len(sec) != 32+mlkem.SeedSize {
		return nil, ErrBadKey
	}
	x, err := ecdh.X25519().NewPrivateKey(sec[:32])
	if err != nil {
		return nil, err
	}
	kem, err := mlkem.NewDecapsulationKey768(sec[32:])
	if err != nil {
		return nil, err
	}
	return &HybridPriv{X: x, KEM: kem}, nil
}

func (p *PQCKeys) pub() (*ecdh.PublicKey, *mlkem.EncapsulationKey768, error) {
	xb, e1 := hex.DecodeString(p.XPub)
	kb, e2 := hex.DecodeString(p.KEMPub)
	if e1 != nil || e2 != nil {
		return nil, nil, errors.New("bad post-quantum public key")
	}
	xp, err := ecdh.X25519().NewPublicKey(xb)
	if err != nil {
		return nil, nil, err
	}
	kp, err := mlkem.NewEncapsulationKey768(kb)
	if err != nil {
		return nil, nil, err
	}
	return xp, kp, nil
}

func hybridKEK(ssX, ssK, keyID, ephPub, recipPub, ct []byte) ([]byte, error) {
	info := append(append(append([]byte("HexArch hybrid X25519+ML-KEM-768 v1|"), ephPub...), recipPub...), ct...)
	return hkdf.Key(sha256.New, append(append([]byte{}, ssX...), ssK...), keyID, string(info), 32)
}

func aeadFor(suite byte, key []byte) (cipher.AEAD, int, error) {
	switch suite {
	case suiteIDXChaCha, suiteIDHybridXC:
		a, err := chacha20poly1305.NewX(key)
		return a, 16, err
	default:
		b, err := aes.NewCipher(key)
		if err != nil {
			return nil, 0, err
		}
		g, err := cipher.NewGCM(b)
		return g, 4, err
	}
}

func nonceFor(prefix []byte, plen int, idx uint64, size int) []byte {
	n := make([]byte, size)
	copy(n, prefix[:plen])
	binary.BigEndian.PutUint64(n[size-8:], idx)
	return n
}

// EncryptSuite streams src into dst using a version 2 header. For hybrid suites dk may be nil and pub is used.
func EncryptSuite(dst io.Writer, src io.Reader, suite string, keyID [8]byte, dk []byte, pub *PQCKeys) (int64, error) {
	sid, err := suiteID(suite)
	if err != nil {
		return 0, err
	}
	fileKey := make([]byte, 32)
	prefix := make([]byte, 16)
	rand.Read(fileKey)
	rand.Read(prefix)
	var wrapped []byte
	if IsHybrid(suite) {
		xp, kp, err := pub.pub()
		if err != nil {
			return 0, err
		}
		eph, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return 0, err
		}
		ssX, err := eph.ECDH(xp)
		if err != nil {
			return 0, err
		}
		ssK, ct := kp.Encapsulate()
		kek, err := hybridKEK(ssX, ssK, keyID[:], eph.PublicKey().Bytes(), xp.Bytes(), ct)
		if err != nil {
			return 0, err
		}
		g, _ := newGCM(kek)
		n := make([]byte, 12)
		rand.Read(n)
		wrapped = append(append(append([]byte{}, eph.PublicKey().Bytes()...), ct...), append(n, g.Seal(nil, n, fileKey, keyID[:])...)...)
	} else {
		if len(dk) != 32 {
			return 0, ErrLocked
		}
		g, _ := newGCM(dk)
		n := make([]byte, 12)
		rand.Read(n)
		wrapped = append(n, g.Seal(nil, n, fileKey, keyID[:])...)
	}
	hdr := []byte(magic)
	hdr = append(hdr, 2, DefaultLog, sid)
	hdr = append(hdr, keyID[:]...)
	hdr = append(hdr, prefix...)
	hdr = binary.BigEndian.AppendUint16(hdr, uint16(len(wrapped)))
	hdr = append(hdr, wrapped...)
	if _, err := dst.Write(hdr); err != nil {
		return 0, err
	}
	aead, plen, err := aeadFor(sid, fileKey)
	if err != nil {
		return 0, err
	}
	cs := 1 << DefaultLog
	cur, next := make([]byte, cs), make([]byte, cs)
	n, err := io.ReadFull(src, cur)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, err
	}
	curN, eof := n, err == io.EOF || err == io.ErrUnexpectedEOF
	var total int64
	var idx uint64
	for {
		var nextN int
		last := eof
		if !eof {
			nextN, err = io.ReadFull(src, next)
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				if nextN == 0 {
					last = true
				}
				eof = true
			} else if err != nil {
				return total, err
			}
		}
		out := aead.Seal(nil, nonceFor(prefix, plen, idx, aead.NonceSize()), cur[:curN], aad(last))
		if _, err := dst.Write(out); err != nil {
			return total, err
		}
		total += int64(curN)
		idx++
		if last {
			return total, nil
		}
		cur, next = next, cur
		curN = nextN
	}
}

// openV2 parses a version 2 header and returns the file AEAD.
func openV2(r io.ReaderAt, dk []byte, priv *HybridPriv) (aead cipher.AEAD, prefix []byte, plen int, shift uint8, hdrSize int64, suiteName string, err error) {
	fx := make([]byte, v2Fixed)
	if _, err = r.ReadAt(fx, 0); err != nil {
		return
	}
	sid := fx[6]
	shift = fx[5]
	var keyID [8]byte
	copy(keyID[:], fx[7:15])
	prefix = append([]byte(nil), fx[15:31]...)
	wl := int(binary.BigEndian.Uint16(fx[31:33]))
	w := make([]byte, wl)
	if _, err = r.ReadAt(w, v2Fixed); err != nil {
		return
	}
	hdrSize = int64(v2Fixed + wl)
	var fk []byte
	switch sid {
	case suiteIDHybrid, suiteIDHybridXC:
		suiteName = SuiteHybrid
		if sid == suiteIDHybridXC {
			suiteName = SuiteHybridXC
		}
		if priv == nil {
			err = ErrLocked
			return
		}
		if wl != 32+mlkem.CiphertextSize768+12+48 {
			err = errors.New("bad hybrid header")
			return
		}
		eph, ct, wk := w[:32], w[32:32+mlkem.CiphertextSize768], w[32+mlkem.CiphertextSize768:]
		var ep *ecdh.PublicKey
		ep, err = ecdh.X25519().NewPublicKey(eph)
		if err != nil {
			return
		}
		var ssX, ssK, kek []byte
		ssX, err = priv.X.ECDH(ep)
		if err != nil {
			return
		}
		ssK, err = priv.KEM.Decapsulate(ct)
		if err != nil {
			return
		}
		kek, err = hybridKEK(ssX, ssK, keyID[:], eph, priv.X.PublicKey().Bytes(), ct)
		if err != nil {
			return
		}
		g, _ := newGCM(kek)
		fk, err = g.Open(nil, wk[:12], wk[12:], keyID[:])
	case suiteIDXChaCha:
		suiteName = SuiteXChaCha
		if len(dk) != 32 {
			err = ErrLocked
			return
		}
		g, _ := newGCM(dk)
		if wl < 12 {
			err = errors.New("bad header")
			return
		}
		fk, err = g.Open(nil, w[:12], w[12:], keyID[:])
	default:
		err = fmt.Errorf("unknown suite id %d", sid)
		return
	}
	if err != nil {
		err = ErrBadKey
		return
	}
	aead, plen, err = aeadFor(sid, fk)
	return
}

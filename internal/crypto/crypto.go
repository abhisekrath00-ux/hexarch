// Package crypto implements HexArch per-file encryption (mode M2), the key
// ring and Shamir secret sharing for the master key.
//
// File format (all integers big endian):
//
//	magic "HXAE" | version(1) | chunkLog2(1) | keyID(8) | noncePrefix(4) |
//	wrappedFileKey(12 nonce + 32 key + 16 tag = 60) | chunk*
//
// Each chunk is AES-256-GCM(fileKey, nonce = noncePrefix||chunkIndex(8),
// aad = 0x01 for the final chunk, 0x00 otherwise). The final flag stops
// truncation attacks. Every chunk is plainChunk+16 bytes except the last.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

const (
	magic      = "HXAE"
	HeaderSize = 4 + 1 + 1 + 8 + 4 + 60
	DefaultLog = 20 // 1 MiB chunks
	tagSize    = 16
)

var ErrLocked = errors.New("encryption keys are locked: unlock the key ring first")
var ErrBadKey = errors.New("wrong key or corrupted data")

// IsEncrypted reports whether the first bytes look like an HXAE file.
func IsEncrypted(head []byte) bool { return len(head) >= 4 && string(head[:4]) == magic }

func newGCM(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func chunkNonce(prefix []byte, idx uint64) []byte {
	n := make([]byte, 12)
	copy(n, prefix)
	binary.BigEndian.PutUint64(n[4:], idx)
	return n
}

func aad(last bool) []byte {
	if last {
		return []byte{1}
	}
	return []byte{0}
}

// Encrypt streams src into dst. It returns the number of plaintext bytes.
func Encrypt(dst io.Writer, src io.Reader, keyID [8]byte, dk []byte) (int64, error) {
	if len(dk) != 32 {
		return 0, ErrLocked
	}
	fileKey := make([]byte, 32)
	prefix := make([]byte, 4)
	if _, err := io.ReadFull(rand.Reader, fileKey); err != nil {
		return 0, err
	}
	if _, err := io.ReadFull(rand.Reader, prefix); err != nil {
		return 0, err
	}
	wrapGCM, err := newGCM(dk)
	if err != nil {
		return 0, err
	}
	wn := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, wn); err != nil {
		return 0, err
	}
	wrapped := append(wn, wrapGCM.Seal(nil, wn, fileKey, keyID[:])...)
	hdr := make([]byte, 0, HeaderSize)
	hdr = append(hdr, magic...)
	hdr = append(hdr, 1, DefaultLog)
	hdr = append(hdr, keyID[:]...)
	hdr = append(hdr, prefix...)
	hdr = append(hdr, wrapped...)
	if len(hdr) != HeaderSize {
		return 0, fmt.Errorf("internal: header size %d", len(hdr))
	}
	if _, err := dst.Write(hdr); err != nil {
		return 0, err
	}
	gcm, err := newGCM(fileKey)
	if err != nil {
		return 0, err
	}
	cs := 1 << DefaultLog
	cur := make([]byte, cs)
	next := make([]byte, cs)
	n, err := io.ReadFull(src, cur)
	var total int64
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, err
	}
	curN := n
	eof := err == io.EOF || err == io.ErrUnexpectedEOF
	var idx uint64
	for {
		var nextN int
		last := eof
		if !eof {
			nextN, err = io.ReadFull(src, next)
			if err == io.EOF || (err == io.ErrUnexpectedEOF) {
				// next may be partial or empty
				if nextN == 0 {
					last = true
				}
				eof = true
			} else if err != nil {
				return total, err
			}
		}
		out := gcm.Seal(nil, chunkNonce(prefix, idx), cur[:curN], aad(last))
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

// Header holds parsed header fields.
type Header struct {
	KeyID      [8]byte
	NoncePref  []byte
	Wrapped    []byte
	ChunkShift uint8
}

// ParseHeader parses the fixed size header.
func ParseHeader(b []byte) (*Header, error) {
	if len(b) < HeaderSize || string(b[:4]) != magic || b[4] != 1 {
		return nil, errors.New("not a HexArch encrypted file")
	}
	h := &Header{ChunkShift: b[5]}
	copy(h.KeyID[:], b[6:14])
	h.NoncePref = append([]byte(nil), b[14:18]...)
	h.Wrapped = append([]byte(nil), b[18:HeaderSize]...)
	return h, nil
}

// Reader decrypts on the fly and supports random access (io.ReadSeeker).
type Reader struct {
	r        io.ReaderAt
	hdr      int64
	plen     int
	gcm      cipher.AEAD
	prefix   []byte
	cs       int64
	encSize  int64
	plain    int64
	pos      int64
	cacheIdx int64
	cache    []byte
}

// NewReader opens an encrypted stream. dk is the data key whose id must match.
func NewReader(r io.ReaderAt, size int64, dk []byte) (*Reader, error) {
	return NewReaderKeys(r, size, dk, nil)
}

// NewReaderKeys opens version 1 and version 2 files. priv is needed for the hybrid post-quantum suites.
func NewReaderKeys(r io.ReaderAt, size int64, dk []byte, priv *HybridPriv) (*Reader, error) {
	if len(dk) != 32 && priv == nil {
		return nil, ErrLocked
	}
	var vb [5]byte
	if _, err := r.ReadAt(vb[:], 0); err != nil {
		return nil, err
	}
	if string(vb[:4]) == magic && vb[4] == 2 {
		aead, prefix, plen, shift, hs, _, err := openV2(r, dk, priv)
		if err != nil {
			return nil, err
		}
		return newReader(r, size, aead, prefix, plen, shift, hs)
	}
	hb := make([]byte, HeaderSize)
	if _, err := r.ReadAt(hb, 0); err != nil {
		return nil, err
	}
	h, err := ParseHeader(hb)
	if err != nil {
		return nil, err
	}
	wrap, err := newGCM(dk)
	if err != nil {
		return nil, err
	}
	fk, err := wrap.Open(nil, h.Wrapped[:12], h.Wrapped[12:], h.KeyID[:])
	if err != nil {
		return nil, ErrBadKey
	}
	gcm, err := newGCM(fk)
	if err != nil {
		return nil, err
	}
	return newReader(r, size, gcm, h.NoncePref, 4, h.ChunkShift, HeaderSize)
}

func newReader(r io.ReaderAt, size int64, gcm cipher.AEAD, prefix []byte, plen int, shift uint8, hdr int64) (*Reader, error) {
	if shift < 10 || shift > 26 {
		return nil, errors.New("encrypted file header is corrupt (chunk size)")
	}
	cs := int64(1) << shift
	body := size - hdr
	if body < tagSize {
		return nil, errors.New("encrypted file truncated")
	}
	full := body / (cs + tagSize)
	rem := body % (cs + tagSize)
	var plain int64
	if rem == 0 {
		// last chunk is full-sized
		plain = full * cs
	} else {
		if rem < tagSize {
			return nil, errors.New("encrypted file truncated")
		}
		plain = full*cs + (rem - tagSize)
	}
	return &Reader{r: r, hdr: hdr, plen: plen, gcm: gcm, prefix: prefix, cs: cs, encSize: size, plain: plain, cacheIdx: -1}, nil
}

// Size is the plaintext size.
func (r *Reader) Size() int64 { return r.plain }

func (r *Reader) loadChunk(idx int64) error {
	if idx == r.cacheIdx {
		return nil
	}
	start := r.hdr + idx*(r.cs+tagSize)
	end := start + r.cs + tagSize
	if end > r.encSize {
		end = r.encSize
	}
	if end <= start {
		return errors.New("encrypted file truncated")
	}
	buf := make([]byte, end-start)
	if _, err := r.r.ReadAt(buf, start); err != nil && err != io.EOF {
		return err
	}
	last := end == r.encSize
	pt, err := r.gcm.Open(nil, nonceFor(r.prefix, r.plen, uint64(idx), r.gcm.NonceSize()), buf, aad(last))
	if err != nil {
		return ErrBadKey
	}
	r.cache, r.cacheIdx = pt, idx
	return nil
}

func (r *Reader) Read(p []byte) (int, error) {
	if r.pos >= r.plain {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && r.pos < r.plain {
		idx := r.pos / r.cs
		if err := r.loadChunk(idx); err != nil {
			return n, err
		}
		off := r.pos - idx*r.cs
		c := copy(p[n:], r.cache[off:])
		n += c
		r.pos += int64(c)
	}
	return n, nil
}

func (r *Reader) Seek(off int64, whence int) (int64, error) {
	var np int64
	switch whence {
	case io.SeekStart:
		np = off
	case io.SeekCurrent:
		np = r.pos + off
	case io.SeekEnd:
		np = r.plain + off
	}
	if np < 0 {
		return 0, errors.New("negative seek")
	}
	r.pos = np
	return np, nil
}

// ---------------------------------------------------------------- key ring

// Keyring is the on-disk description of the data key (DK). The DK is wrapped
// by a key-encryption key (KEK) that is derived from a passphrase or
// reconstructed from Shamir shares. The same JSON is written to every disk so
// a disk can be decrypted with only this file, the free decrypt tool and the key.
type Keyring struct {
	Version   int      `json:"version"`
	KeyID     string   `json:"key_id"` // hex of 8 bytes
	Mode      string   `json:"mode"`   // "passphrase" or "shamir"
	Salt      string   `json:"salt,omitempty"`
	N         int      `json:"scrypt_n,omitempty"`
	K         int      `json:"k,omitempty"`
	Shares    int      `json:"shares,omitempty"`
	WrappedDK string   `json:"wrapped_dk"`
	Created   string   `json:"created"`
	PQC       *PQCKeys `json:"pqc,omitempty"`
}

func (k *Keyring) ID() ([8]byte, error) {
	var out [8]byte
	b, err := hex.DecodeString(k.KeyID)
	if err != nil || len(b) != 8 {
		return out, errors.New("bad key id")
	}
	copy(out[:], b)
	return out, nil
}

func wrapDK(kek, dk []byte, id [8]byte) (string, error) {
	g, err := newGCM(kek)
	if err != nil {
		return "", err
	}
	n := make([]byte, 12)
	rand.Read(n)
	return hex.EncodeToString(append(n, g.Seal(nil, n, dk, id[:])...)), nil
}

// NewPassphraseKeyring creates a keyring protected by a passphrase and returns the DK.
func NewPassphraseKeyring(pass string) (*Keyring, []byte, error) {
	if len(pass) < 10 {
		return nil, nil, errors.New("passphrase must be at least 10 characters")
	}
	dk := make([]byte, 32)
	rand.Read(dk)
	var id [8]byte
	rand.Read(id[:])
	salt := make([]byte, 16)
	rand.Read(salt)
	kek, err := scrypt.Key([]byte(pass), salt, 1<<15, 8, 1, 32)
	if err != nil {
		return nil, nil, err
	}
	w, err := wrapDK(kek, dk, id)
	if err != nil {
		return nil, nil, err
	}
	return &Keyring{Version: 1, KeyID: hex.EncodeToString(id[:]), Mode: "passphrase", Salt: hex.EncodeToString(salt), N: 1 << 15, WrappedDK: w, Created: time.Now().UTC().Format(time.RFC3339)}, dk, nil
}

// NewShamirKeyring creates a keyring whose KEK is split into n shares, any k of
// which unlock it. The shares are returned once and are never stored.
func NewShamirKeyring(k, n int) (*Keyring, []byte, []string, error) {
	if k < 2 || n < k || n > 16 {
		return nil, nil, nil, errors.New("need 2 <= k <= n <= 16")
	}
	dk := make([]byte, 32)
	kek := make([]byte, 32)
	rand.Read(dk)
	rand.Read(kek)
	var id [8]byte
	rand.Read(id[:])
	w, err := wrapDK(kek, dk, id)
	if err != nil {
		return nil, nil, nil, err
	}
	shares, err := SplitSecret(kek, k, n)
	if err != nil {
		return nil, nil, nil, err
	}
	return &Keyring{Version: 1, KeyID: hex.EncodeToString(id[:]), Mode: "shamir", K: k, Shares: n, WrappedDK: w, Created: time.Now().UTC().Format(time.RFC3339)}, dk, shares, nil
}

// Unlock returns the DK. For passphrase mode secret has one element, for
// shamir mode it holds the share strings.
func (k *Keyring) Unlock(secret []string) ([]byte, error) {
	var kek []byte
	var err error
	switch k.Mode {
	case "passphrase":
		if len(secret) != 1 {
			return nil, errors.New("passphrase required")
		}
		salt, _ := hex.DecodeString(k.Salt)
		kek, err = scrypt.Key([]byte(secret[0]), salt, k.N, 8, 1, 32)
		if err != nil {
			return nil, err
		}
	case "shamir":
		if len(secret) < k.K {
			return nil, fmt.Errorf("need %d shares, got %d", k.K, len(secret))
		}
		kek, err = CombineShares(secret)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unknown keyring mode")
	}
	raw, err := hex.DecodeString(k.WrappedDK)
	if err != nil || len(raw) < 12+32+16 {
		return nil, errors.New("corrupt keyring")
	}
	id, err := k.ID()
	if err != nil {
		return nil, err
	}
	g, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	dk, err := g.Open(nil, raw[:12], raw[12:], id[:])
	if err != nil {
		return nil, ErrBadKey
	}
	return dk, nil
}

// RewrapPassphrase returns a copy of a passphrase keyring that is unlocked by newPass.
// The data key and key id stay the same, so no file has to be re-encrypted.
func (k *Keyring) RewrapPassphrase(dk []byte, newPass string) (*Keyring, error) {
	if k.Mode != "passphrase" {
		return nil, errors.New("only a passphrase key ring can change its passphrase")
	}
	if len(newPass) < 10 {
		return nil, errors.New("passphrase must be at least 10 characters")
	}
	id, err := k.ID()
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	kek, err := scrypt.Key([]byte(newPass), salt, 1<<15, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	w, err := wrapDK(kek, dk, id)
	if err != nil {
		return nil, err
	}
	nk := *k
	nk.Salt, nk.N, nk.WrappedDK = hex.EncodeToString(salt), 1<<15, w
	return &nk, nil
}

func (k *Keyring) JSON() []byte { b, _ := json.MarshalIndent(k, "", "  "); return b }

func ParseKeyring(b []byte) (*Keyring, error) {
	var k Keyring
	if err := json.Unmarshal(b, &k); err != nil {
		return nil, err
	}
	return &k, nil
}

// SealSmall encrypts a short secret (e.g. a BitLocker recovery password) with the DK.
func SealSmall(dk, plain []byte) (string, error) {
	g, err := newGCM(dk)
	if err != nil {
		return "", err
	}
	n := make([]byte, 12)
	rand.Read(n)
	return hex.EncodeToString(append(n, g.Seal(nil, n, plain, nil)...)), nil
}

func OpenSmall(dk []byte, s string) ([]byte, error) {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) < 28 {
		return nil, errors.New("corrupt sealed value")
	}
	g, err := newGCM(dk)
	if err != nil {
		return nil, err
	}
	return g.Open(nil, raw[:12], raw[12:], nil)
}

func ConstEq(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

// ---------------------------------------------------------------- Shamir

var expT [512]byte
var logT [256]byte

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		expT[i] = byte(x)
		logT[x] = byte(i)
		// multiply by generator 3
		x ^= x << 1
		if x&0x100 != 0 {
			x ^= 0x11b
		}
	}
	for i := 255; i < 512; i++ {
		expT[i] = expT[i-255]
	}
}

func gmul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return expT[int(logT[a])+int(logT[b])]
}
func gdiv(a, b byte) byte {
	if b == 0 {
		panic("div by zero")
	}
	if a == 0 {
		return 0
	}
	return expT[int(logT[a])+255-int(logT[b])]
}

// SplitSecret splits secret into n shares needing k to recover.
func SplitSecret(secret []byte, k, n int) ([]string, error) {
	if k < 2 || n < k || n > 255 {
		return nil, errors.New("bad k/n")
	}
	ys := make([][]byte, n)
	for i := range ys {
		ys[i] = make([]byte, len(secret))
	}
	coef := make([]byte, k)
	for bi, s := range secret {
		coef[0] = s
		rand.Read(coef[1:])
		for i := 0; i < n; i++ {
			x := byte(i + 1)
			// Horner
			var y byte
			for j := k - 1; j >= 0; j-- {
				y = gmul(y, x) ^ coef[j]
			}
			ys[i][bi] = y
		}
	}
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("hxs1-%d-%d-%s", k, i+1, hex.EncodeToString(ys[i]))
	}
	return out, nil
}

// CombineShares recovers the secret from share strings.
func CombineShares(shares []string) ([]byte, error) {
	type sh struct {
		x byte
		y []byte
	}
	var list []sh
	seen := map[int]bool{}
	k := 0
	for _, s := range shares {
		s = strings.TrimSpace(s)
		p := strings.Split(s, "-")
		if len(p) != 4 || p[0] != "hxs1" {
			return nil, errors.New("bad share format")
		}
		var kk, idx int
		fmt.Sscanf(p[1], "%d", &kk)
		fmt.Sscanf(p[2], "%d", &idx)
		y, err := hex.DecodeString(p[3])
		if err != nil || idx < 1 || idx > 255 {
			return nil, errors.New("bad share")
		}
		if seen[idx] {
			continue
		}
		seen[idx] = true
		k = kk
		list = append(list, sh{byte(idx), y})
	}
	if len(list) < k || k == 0 {
		return nil, fmt.Errorf("need %d distinct shares", k)
	}
	list = list[:k]
	l := len(list[0].y)
	secret := make([]byte, l)
	for bi := 0; bi < l; bi++ {
		var acc byte
		for i := range list {
			num, den := byte(1), byte(1)
			for j := range list {
				if i == j {
					continue
				}
				num = gmul(num, list[j].x)
				den = gmul(den, list[i].x^list[j].x)
			}
			acc ^= gmul(list[i].y[bi], gdiv(num, den))
		}
		secret[bi] = acc
	}
	return secret, nil
}

// hexsign: release signing helper (ed25519). Free, small dependencies.
//
//	hexsign keygen  -out release.key -pub release.pub   (asks for a passphrase; the key file is encrypted)
//	hexsign sign    -key release.key FILE...            -> FILE.sig  (asks for the passphrase)
//	hexsign verify  -pub release.pub FILE...
//
// The passphrase is typed by the key owner and never stored. For scripts it can be
// taken from the environment variable HEXSIGN_PASSPHRASE. A plain hex key file
// (older releases) still works for sign and verify.
package main

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

const magic = "HXKEY1"
const iterations = 600000

func die(e error) {
	fmt.Fprintln(os.Stderr, "hexsign:", e)
	os.Exit(1)
}

func must(e error) {
	if e != nil {
		die(e)
	}
}

func askPass(prompt string) string {
	if v := os.Getenv("HEXSIGN_PASSPHRASE"); v != "" {
		return v
	}
	fmt.Fprint(os.Stderr, prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		must(err)
		return string(b)
	}
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimRight(s, "\r\n")
}

func seal(priv []byte, pass string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	k, err := pbkdf2.Key(sha256.New, pass, salt, iterations, 32)
	must(err)
	blk, _ := aes.NewCipher(k)
	g, _ := cipher.NewGCM(blk)
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	ct := g.Seal(nil, nonce, priv, []byte(magic))
	return magic + ":" + hex.EncodeToString(salt) + ":" + hex.EncodeToString(nonce) + ":" + hex.EncodeToString(ct) + "\n"
}

func open(txt string, pass string) ([]byte, error) {
	p := strings.Split(strings.TrimSpace(txt), ":")
	if len(p) != 4 || p[0] != magic {
		return nil, fmt.Errorf("not an encrypted HexArch key file")
	}
	salt, e1 := hex.DecodeString(p[1])
	nonce, e2 := hex.DecodeString(p[2])
	ct, e3 := hex.DecodeString(p[3])
	if e1 != nil || e2 != nil || e3 != nil {
		return nil, fmt.Errorf("key file is damaged")
	}
	k, err := pbkdf2.Key(sha256.New, pass, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	blk, _ := aes.NewCipher(k)
	g, _ := cipher.NewGCM(blk)
	if len(nonce) != g.NonceSize() || len(salt) < 8 {
		return nil, fmt.Errorf("key file is damaged")
	}
	pt, err := g.Open(nil, nonce, ct, []byte(magic))
	if err != nil {
		return nil, fmt.Errorf("wrong passphrase or damaged key file")
	}
	return pt, nil
}

func loadKey(f string) []byte {
	b, err := os.ReadFile(f)
	must(err)
	if strings.HasPrefix(string(b), magic+":") {
		k, err := open(string(b), askPass("Key passphrase: "))
		must(err)
		return k
	}
	r, err := hex.DecodeString(strings.TrimSpace(string(b)))
	must(err)
	return r
}

func readHex(f string) []byte {
	b, err := os.ReadFile(f)
	must(err)
	r, err := hex.DecodeString(strings.TrimSpace(string(b)))
	must(err)
	return r
}

func main() {
	if len(os.Args) < 2 {
		die(fmt.Errorf("usage: hexsign keygen|sign|verify"))
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	key := fs.String("key", "", "private key file")
	pub := fs.String("pub", "", "public key file")
	out := fs.String("out", "", "private key output")
	plain := fs.Bool("plain", false, "keygen: write an unencrypted key (automation only)")
	fs.Parse(os.Args[2:])
	switch os.Args[1] {
	case "keygen":
		if *out == "" || *pub == "" {
			die(fmt.Errorf("keygen needs -out and -pub"))
		}
		if _, err := os.Stat(*out); err == nil {
			die(fmt.Errorf("%s already exists; refusing to overwrite a key", *out))
		}
		p, s, _ := ed25519.GenerateKey(rand.Reader)
		body := hex.EncodeToString(s) + "\n"
		if !*plain {
			a := askPass("Choose a passphrase for the new release key (12+ characters): ")
			if len(a) < 12 {
				die(fmt.Errorf("passphrase too short"))
			}
			if os.Getenv("HEXSIGN_PASSPHRASE") == "" && askPass("Type it again: ") != a {
				die(fmt.Errorf("passphrases differ"))
			}
			body = seal(s, a)
		}
		must(os.WriteFile(*out, []byte(body), 0o600))
		must(os.WriteFile(*pub, []byte(hex.EncodeToString(p)+"\n"), 0o644))
		fp := sha256.Sum256(p)
		fmt.Printf("Private key written to %s (keep it and the passphrase safe; no one can recover either).\nPublic key written to %s\nPublic key fingerprint (SHA-256): %s\n", *out, *pub, hex.EncodeToString(fp[:]))
	case "sign":
		k := loadKey(*key)
		for _, f := range fs.Args() {
			d, err := os.ReadFile(f)
			must(err)
			must(os.WriteFile(f+".sig", []byte(hex.EncodeToString(ed25519.Sign(ed25519.PrivateKey(k), d))+"\n"), 0o644))
			fmt.Println("signed", f)
		}
	case "verify":
		p := readHex(*pub)
		for _, f := range fs.Args() {
			d, err := os.ReadFile(f)
			must(err)
			sig := readHex(f + ".sig")
			if !ed25519.Verify(ed25519.PublicKey(p), d, sig) {
				die(fmt.Errorf("BAD SIGNATURE: %s", f))
			}
			fmt.Println("OK", f)
		}
	default:
		die(fmt.Errorf("unknown command %s", os.Args[1]))
	}
}

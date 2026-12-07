// hexsign: release signing helper (ed25519). Free, stdlib only.
//   hexsign keygen  -out release.key -pub keys/release.pub
//   hexsign sign    -key release.key FILE   -> FILE.sig
//   hexsign verify  -pub keys/release.pub FILE
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"
)

func die(e error) {
	fmt.Fprintln(os.Stderr, "hexsign:", e)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		die(fmt.Errorf("usage: hexsign keygen|sign|verify"))
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	key := fs.String("key", "", "private key file")
	pub := fs.String("pub", "", "public key file")
	out := fs.String("out", "", "private key output")
	fs.Parse(os.Args[2:])
	switch os.Args[1] {
	case "keygen":
		p, s, _ := ed25519.GenerateKey(rand.Reader)
		must(os.WriteFile(*out, []byte(hex.EncodeToString(s)+"\n"), 0o600))
		must(os.WriteFile(*pub, []byte(hex.EncodeToString(p)+"\n"), 0o644))
	case "sign":
		k := readHex(*key)
		for _, f := range fs.Args() {
			d, err := os.ReadFile(f)
			must(err)
			must(os.WriteFile(f+".sig", []byte(hex.EncodeToString(ed25519.Sign(ed25519.PrivateKey(k), d))+"\n"), 0o644))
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
	}
}
func must(e error) {
	if e != nil {
		die(e)
	}
}
func readHex(f string) []byte {
	b, err := os.ReadFile(f)
	must(err)
	r, err := hex.DecodeString(strings.TrimSpace(string(b)))
	must(err)
	return r
}

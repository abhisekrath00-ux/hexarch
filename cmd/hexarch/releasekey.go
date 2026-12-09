package main

import (
	"bufio"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/hexmon/hexarch/internal/crypto"
	"golang.org/x/term"
)

// hexarch release-keygen -out release.key -pub release.pub
// Generates the release signing key on this device. The owner only chooses the
// passphrase; the private key never leaves the device. Same file format as
// hexsign keygen. Passphrase comes from HEXSIGN_PASSPHRASE when set (scripts),
// otherwise it is asked interactively with a confirmation.
func releaseKeygen(args []string) {
	fs := flag.NewFlagSet("release-keygen", flag.ExitOnError)
	out := fs.String("out", "", "sealed private key output file")
	pub := fs.String("pub", "", "public key output file")
	fs.Parse(args)
	if *out == "" || *pub == "" {
		fmt.Fprintln(os.Stderr, "usage: hexarch release-keygen -out release.key -pub release.pub")
		os.Exit(2)
	}
	if _, err := os.Stat(*out); err == nil {
		fmt.Fprintln(os.Stderr, *out+" already exists; refusing to overwrite a key")
		os.Exit(1)
	}
	pass := os.Getenv("HEXSIGN_PASSPHRASE")
	if pass == "" {
		pass = askKeyPass("Choose a passphrase for the release key (12+ characters): ")
		if len(pass) >= crypto.ReleaseKeyMinPass {
			if again := askKeyPass("Type it again: "); again != pass {
				fmt.Fprintln(os.Stderr, "passphrases differ")
				os.Exit(1)
			}
		}
	}
	if len(pass) < crypto.ReleaseKeyMinPass {
		fmt.Fprintf(os.Stderr, "passphrase too short (need %d+ characters)\n", crypto.ReleaseKeyMinPass)
		os.Exit(1)
	}
	pubKey, priv, err := crypto.GenerateReleaseKeyPair()
	check(err)
	sealed, err := crypto.SealReleaseKey(priv, pass)
	check(err)
	check(os.WriteFile(*out, []byte(sealed), 0o600))
	check(os.WriteFile(*pub, []byte(hex.EncodeToString(pubKey)+"\n"), 0o644))
	fmt.Printf("Release key generated on this device.\nPrivate key: %s (encrypted; back it up to two offline places, keep the passphrase separately)\nPublic key:  %s\nFingerprint (SHA-256): %s\n", *out, *pub, crypto.ReleaseFingerprint(pubKey))
}

func askKeyPass(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		check(err)
		return string(b)
	}
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimRight(s, "\r\n")
}

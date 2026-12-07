package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hexmon/hexarch/internal/crypto"
)

// runDecrypt is the free offline decrypt tool. It needs no server, no database and no config:
// only the key ring file (_ARCHIVE/keyring.json on every disk), the file and the password or shares.
func runDecrypt(args []string) {
	fs := flag.NewFlagSet("decrypt", flag.ExitOnError)
	kr := fs.String("keyring", "", "key ring file (default: _ARCHIVE/keyring.json found next to the input)")
	in := fs.String("in", "", "encrypted file or a folder (all HexArch encrypted files inside are decrypted)")
	out := fs.String("out", "", "output file or folder")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: hexarch decrypt -in FILE_OR_FOLDER -out OUTPUT [-keyring keyring.json]\nThe password is read from HEXARCH_PASSPHRASE or asked for. For a split key put one share per line in HEXARCH_SHARES or type them, finish with an empty line.")
	}
	fs.Parse(args)
	if *in == "" || *out == "" {
		fs.Usage()
		os.Exit(2)
	}
	kp := *kr
	if kp == "" {
		start := filepath.Dir(*in)
		if st, e := os.Stat(*in); e == nil && st.IsDir() {
			start = *in
		}
		for d := start; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, "_ARCHIVE", "keyring.json")); err == nil {
				kp = filepath.Join(d, "_ARCHIVE", "keyring.json")
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	if kp == "" {
		check(fmt.Errorf("key ring not found, pass -keyring"))
	}
	raw, err := os.ReadFile(kp)
	check(err)
	ring, err := crypto.ParseKeyring(raw)
	check(err)
	var secret []string
	if ring.Mode == "passphrase" {
		p := os.Getenv("HEXARCH_PASSPHRASE")
		if p == "" {
			fmt.Fprint(os.Stderr, "Password: ")
			p, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		secret = []string{strings.TrimRight(p, "\r\n")}
	} else {
		if v := os.Getenv("HEXARCH_SHARES"); v != "" {
			secret = strings.Fields(v)
		} else {
			fmt.Fprintf(os.Stderr, "Enter %d shares, one per line, empty line to finish:\n", ring.K)
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() && strings.TrimSpace(sc.Text()) != "" {
				secret = append(secret, strings.TrimSpace(sc.Text()))
			}
		}
	}
	dk, err := ring.Unlock(secret)
	check(err)
	var priv *crypto.HybridPriv
	if ring.PQC != nil {
		priv, err = ring.PQC.Priv(dk)
		check(err)
	}
	one := func(src, dst string) error {
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		st, _ := f.Stat()
		head := make([]byte, 4)
		f.ReadAt(head, 0)
		if !crypto.IsEncrypted(head) {
			return fmt.Errorf("not an encrypted HexArch file")
		}
		r, err := crypto.NewReaderKeys(f, st.Size(), dk, priv)
		if err != nil {
			return err
		}
		os.MkdirAll(filepath.Dir(dst), 0o755)
		w, err := os.Create(dst)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, r); err != nil {
			w.Close()
			os.Remove(dst)
			return err
		}
		return w.Close()
	}
	st, err := os.Stat(*in)
	check(err)
	if !st.IsDir() {
		check(one(*in, *out))
		fmt.Println("decrypted", *in, "->", *out)
		return
	}
	n, bad := 0, 0
	filepath.Walk(*in, func(p string, i os.FileInfo, e error) error {
		if e != nil || i.IsDir() || strings.Contains(p, string(filepath.Separator)+"_ARCHIVE"+string(filepath.Separator)) {
			return nil
		}
		rel, _ := filepath.Rel(*in, p)
		if err := one(p, filepath.Join(*out, rel)); err != nil {
			if !strings.Contains(err.Error(), "not an encrypted") {
				fmt.Fprintln(os.Stderr, "FAILED", rel, err)
				bad++
			}
			return nil
		}
		n++
		return nil
	})
	fmt.Printf("decrypted %d files, %d failed\n", n, bad)
	if bad > 0 {
		os.Exit(1)
	}
}

package core

import (
	"strings"
	"testing"
)

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"a.txt", "../../x", "con", "a\x00b", "é/ü", strings.Repeat("x", 600)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		o := SafeName(s)
		if strings.ContainsAny(o, "/\\\x00") || o == ".." {
			t.Fatalf("unsafe result %q from %q", o, s)
		}
	})
}

func FuzzParseIPv4CIDR(f *testing.F) {
	f.Add("10.0.0.1/24")
	f.Add("::1/64")
	f.Fuzz(func(t *testing.T, s string) { ParseIPv4CIDR(s) })
}

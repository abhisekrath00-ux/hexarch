package core

import "testing"

func TestConfigValidate(t *testing.T) {
	c := &Config{Role: "bogus", Listen: "8443", DatabaseURL: "mysql://x"}
	c.Defaults()
	c.Role = "bogus"
	if len(ConfigErrors(c.Validate())) < 3 {
		t.Fatalf("expected role, listen and database errors: %v", c.Validate())
	}
	g := &Config{}
	g.Defaults()
	g.DiskGlobs = []string{"/srv/x/*"}
	g.DatabaseURL = "postgres://u:p@127.0.0.1:5432/hexarch"
	if e := ConfigErrors(g.Validate()); len(e) != 0 {
		t.Fatalf("defaults must validate: %v", e)
	}
	if redactURL("postgres://u:secret@h/db") == "postgres://u:secret@h/db" {
		t.Fatal("password not redacted")
	}
}

package core

import (
	"path/filepath"
	"testing"
)

func TestMigrateSQLiteToPG(t *testing.T) {
	dsn, done := TestDatabase()
	defer done()
	if dsn == "" {
		t.Skip("needs HEXARCH_TEST_PG")
	}
	src := filepath.Join(t.TempDir(), "catalog.db")
	db, err := OpenDB(src)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO users(name,full_name,pass_hash,role,must_change,created,email) VALUES('a','A','x','admin',0,1,'')`)
	db.Exec(`INSERT INTO users(name,full_name,pass_hash,role,must_change,created,email) VALUES('b','B','x','standard',0,1,'')`)
	db.SetSetting("org_name", "Migrated Org")
	db.Close()
	rep, err := MigrateSQLiteToPG(src, dsn, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep {
		if r.Src != r.Dst {
			t.Fatalf("%s: %d vs %d", r.Table, r.Src, r.Dst)
		}
	}
	pg, err := OpenDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if pg.Setting("org_name") != "Migrated Org" {
		t.Fatal("setting lost")
	}
	// new rows after the copy must not collide with copied ids
	if _, err := pg.Exec(`INSERT INTO users(name,full_name,pass_hash,role,must_change,created,email) VALUES('c','C','x','standard',0,1,'')`); err != nil {
		t.Fatal("sequence not advanced: ", err)
	}
	if _, err := MigrateSQLiteToPG(src, dsn, false, nil); err == nil {
		t.Fatal("non-empty target must be refused")
	}
}

func TestSQLiteIsExplicitOptIn(t *testing.T) {
	t.Setenv("HEXARCH_DATABASE_URL", "")
	t.Setenv("HEXARCH_DATABASE", "")
	c := &Config{}
	c.Defaults()
	has := func(cs []Check) bool {
		for _, x := range cs {
			if x.Name == "database" && !x.OK && x.Level == "error" {
				return true
			}
		}
		return false
	}
	if !has(c.Validate()) {
		t.Fatal("no database configured must be an error")
	}
	c.Database = "sqlite"
	if has(c.Validate()) {
		t.Fatal("explicit sqlite must pass")
	}
	c.Database = ""
	c.DatabaseURL = "postgres://u:p@h:5432/d"
	if has(c.Validate()) {
		t.Fatal("postgres url must pass")
	}
}

package core

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// TestDatabase returns a catalog URL for a test. With HEXARCH_TEST_PG set to a PostgreSQL
// admin URL it creates a fresh database (dropped by the returned cleanup); otherwise the
// URL is empty and the test uses SQLite.
func TestDatabase() (string, func()) {
	base := os.Getenv("HEXARCH_TEST_PG")
	if base == "" {
		return "", func() {}
	}
	name := fmt.Sprintf("hx_%d", time.Now().UnixNano())
	adm, err := sql.Open("pgx", base)
	if err != nil {
		panic(err)
	}
	if _, err := adm.Exec("CREATE DATABASE " + name); err != nil {
		panic(err)
	}
	u, _ := url.Parse(base)
	u.Path = "/" + name
	return u.String(), func() {
		adm.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		adm.Close()
	}
}

var _ = strings.TrimSpace

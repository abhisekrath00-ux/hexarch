package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// serialCol lists the tables whose auto-generated key is read back after INSERT.
var serialCol = map[string]string{
	"users": "id", "api_tokens": "id", "webhooks": "id", "delete_requests": "id", "files": "rid", "policies": "id", "templates": "id",
	"alerts": "id", "audit": "id", "jobs": "id", "saved_searches": "id",
}

// upsertKey gives the conflict target for "INSERT OR REPLACE" on PostgreSQL.
var upsertKey = map[string]string{"roles": "name", "meta": "k", "ingest_creds": "endpoint,\"user\""}

type pgResult struct{ id int64 }

func (r pgResult) LastInsertId() (int64, error) { return r.id, nil }
func (r pgResult) RowsAffected() (int64, error) { return 0, errors.New("not supported") }

var (
	reInsOrIgnore  = regexp.MustCompile(`(?is)^\s*INSERT\s+OR\s+IGNORE\s+INTO\s+`)
	reInsOrReplace = regexp.MustCompile(`(?is)^\s*INSERT\s+OR\s+REPLACE\s+INTO\s+(\w+)\s*\(([^)]*)\)`)
	reInsert       = regexp.MustCompile(`(?is)^\s*INSERT\s+INTO\s+(\w+)`)
	reNocaseEq     = regexp.MustCompile(`([\w.]+)\s*=\s*\?\s+COLLATE\s+NOCASE`)
	reNocaseOrd    = regexp.MustCompile(`([\w.]+)\s+COLLATE\s+NOCASE`)
	reLike         = regexp.MustCompile(`(?i)\bLIKE\b`)
	reUserEq       = regexp.MustCompile(`(?i)(FROM users WHERE name)\s*=\s*\?`)
	reWord         = func(w string) *regexp.Regexp { return regexp.MustCompile(`(?i)\b` + w + `\b`) }
	reInstr        = reWord("instr")
	reRowid        = reWord("rowid")
	reGroupConcat  = regexp.MustCompile(`(?i)group_concat\(([^)]*)\)`)
	reDateUnix     = regexp.MustCompile(`(?i)date\((\w+),\s*'unixepoch'\)`)
)

// toPG translates one SQLite-style statement to PostgreSQL.
func toPG(q string) string {
	suffix := ""
	if reInsOrIgnore.MatchString(q) {
		q = reInsOrIgnore.ReplaceAllString(q, "INSERT INTO ")
		suffix = " ON CONFLICT DO NOTHING"
	} else if m := reInsOrReplace.FindStringSubmatch(q); m != nil {
		var sets []string
		for _, c := range strings.Split(m[2], ",") {
			c = strings.TrimSpace(c)
			if strings.EqualFold(c, "user") {
				c = `"user"`
			}
			if !strings.Contains(upsertKey[m[1]], c) {
				sets = append(sets, c+"=excluded."+c)
			}
		}
		q = strings.Replace(q, "INSERT OR REPLACE INTO", "INSERT INTO", 1)
		suffix = " ON CONFLICT (" + upsertKey[m[1]] + ") DO UPDATE SET " + strings.Join(sets, ",")
	}
	q = reUserEq.ReplaceAllString(q, "FROM users WHERE lower(name)=lower(?)")
	q = reNocaseEq.ReplaceAllString(q, "lower($1)=lower(?)")
	q = reNocaseOrd.ReplaceAllString(q, "lower($1)")
	q = reLike.ReplaceAllString(q, "ILIKE")
	q = reDateUnix.ReplaceAllString(q, "to_char(to_timestamp($1) AT TIME ZONE 'UTC','YYYY-MM-DD')")
	q = reInstr.ReplaceAllString(q, "strpos")
	q = reRowid.ReplaceAllString(q, "rid")
	q = reGroupConcat.ReplaceAllString(q, "string_agg(($1)::text,',')")
	// walk the statement: quote the reserved word "user", number the placeholders, skip literals
	var b strings.Builder
	n := 0
	inStr := false
	for i := 0; i < len(q); {
		ch := q[i]
		if ch == '\'' {
			inStr = !inStr
			b.WriteByte(ch)
			i++
			continue
		}
		if inStr {
			b.WriteByte(ch)
			i++
			continue
		}
		if ch == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
			i++
			continue
		}
		if (ch == 'u' || ch == 'U') && i+4 <= len(q) && strings.EqualFold(q[i:i+4], "user") && (i == 0 || !isIdent(q[i-1])) && (i+4 == len(q) || !isIdent(q[i+4])) {
			b.WriteString(`"user"`)
			i += 4
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return strings.TrimRight(b.String(), "; \n\t") + suffix
}

func isIdent(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '"'
}

type execer interface {
	ExecContext(ctx context.Context, q string, a ...any) (sql.Result, error)
	QueryContext(ctx context.Context, q string, a ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, a ...any) *sql.Row
}

func (d *DB) pgExec(e execer, q string, args []any) (sql.Result, error) {
	q = toPG(q)
	if m := reInsert.FindStringSubmatch(q); m != nil {
		if col, ok := serialCol[strings.ToLower(m[1])]; ok {
			var id int64
			err := e.QueryRowContext(context.Background(), q+" RETURNING "+col, args...).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return pgResult{0}, nil
			}
			return pgResult{id}, err
		}
	}
	return e.ExecContext(context.Background(), q, args...)
}

func (d *DB) Exec(q string, args ...any) (sql.Result, error) {
	defer d.noteWrite(q)
	if d.PG {
		return d.pgExec(d.DB, q, args)
	}
	return d.DB.Exec(q, args...)
}
func (d *DB) Query(q string, args ...any) (*sql.Rows, error) {
	if d.PG {
		q = toPG(q)
	}
	return d.DB.Query(q, args...)
}
func (d *DB) QueryRow(q string, args ...any) *sql.Row {
	if d.PG {
		q = toPG(q)
	}
	return d.DB.QueryRow(q, args...)
}

// Tx is a transaction with the same dialect handling as DB.
type Tx struct {
	*sql.Tx
	d       *DB
	touched []string
}

func (t *Tx) Commit() error {
	err := t.Tx.Commit()
	if err == nil {
		for _, q := range t.touched {
			t.d.noteWrite(q)
		}
	}
	return err
}

func (d *DB) Begin() (*Tx, error) {
	t, err := d.DB.Begin()
	if err != nil {
		return nil, err
	}
	return &Tx{Tx: t, d: d}, nil
}
func (t *Tx) Exec(q string, args ...any) (sql.Result, error) {
	if len(t.touched) < 64 {
		t.touched = append(t.touched, q)
	}
	if t.d.PG {
		return t.d.pgExec(t.Tx, q, args)
	}
	return t.Tx.Exec(q, args...)
}
func (t *Tx) Query(q string, args ...any) (*sql.Rows, error) {
	if t.d.PG {
		q = toPG(q)
	}
	return t.Tx.Query(q, args...)
}
func (t *Tx) QueryRow(q string, args ...any) *sql.Row {
	if t.d.PG {
		q = toPG(q)
	}
	return t.Tx.QueryRow(q, args...)
}

// pgSchema derives the PostgreSQL schema from the SQLite one.
func pgSchema() string {
	s := schema
	r := strings.NewReplacer(
		"INTEGER PRIMARY KEY AUTOINCREMENT", "BIGSERIAL PRIMARY KEY",
		"INTEGER", "BIGINT", "REAL", "DOUBLE PRECISION",
		"name TEXT UNIQUE COLLATE NOCASE", "name TEXT",
		"files(name COLLATE NOCASE)", "files(lower(name))",
		" user TEXT", ` "user" TEXT`, "(user TEXT", `("user" TEXT`,
		"ingest_creds(endpoint TEXT, user TEXT", `ingest_creds(endpoint TEXT, "user" TEXT`,
		"PRIMARY KEY(endpoint, user)", `PRIMARY KEY(endpoint, "user")`,
	)
	s = r.Replace(s)
	var out []string
	for _, st := range strings.Split(s, ";\n") {
		if strings.Contains(st, "VIRTUAL TABLE") {
			continue
		}
		out = append(out, st)
	}
	s = strings.Join(out, ";\n")
	s += `
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_lname ON users(lower(name));
CREATE TABLE IF NOT EXISTS files_fts(rid BIGINT PRIMARY KEY, doc tsvector);
CREATE INDEX IF NOT EXISTS idx_files_fts ON files_fts USING GIN(doc);
CREATE INDEX IF NOT EXISTS idx_files_project_upload ON files(project, upload_ts DESC) WHERE deleted=0 AND is_current=1;
CREATE INDEX IF NOT EXISTS idx_files_plainsha ON files(plain_sha256);
CREATE INDEX IF NOT EXISTS idx_tags_file ON file_tags(file_id);
CREATE INDEX IF NOT EXISTS idx_copies_file ON file_copies(file_id);
`
	return s
}

func openPG(dsn string) (*DB, error) {
	// simple protocol: values are interpolated client side, so the SQLite-style
	// untyped arguments used across the code base work against typed columns.
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if !strings.Contains(dsn, "default_query_exec_mode") {
		dsn += sep + "default_query_exec_mode=simple_protocol"
		sep = "&"
	}
	// pgx refuses the simple protocol unless the session encoding is UTF-8; a
	// cluster initialized under a C/POSIX locale defaults to SQL_ASCII and every
	// write would fail. Pin the session encoding (server may stay any encoding).
	if !strings.Contains(dsn, "client_encoding") {
		dsn += sep + "client_encoding=UTF8"
	}
	d, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(32)
	d.SetMaxIdleConns(16)
	d.SetConnMaxLifetime(30 * time.Minute)
	var lastErr error
	for i := 0; i < 30; i++ {
		if lastErr = d.Ping(); lastErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if lastErr != nil {
		return nil, fmt.Errorf("postgres: %w", lastErr)
	}
	db := &DB{DB: d, PG: true, Path: "postgres"}
	// A hot standby (HA replica) must not run schema work: migrations arrive through the WAL.
	// The catalog stays read-only until ha_promote_command promotes this node at takeover.
	var inRecovery bool
	if err := d.QueryRow(`SELECT pg_is_in_recovery()`).Scan(&inRecovery); err == nil && inRecovery {
		db.Replica = true
		return db, nil
	}
	// one installer at a time: advisory lock keeps concurrent starts from racing on the schema
	conn, err := d.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.ExecContext(context.Background(), `SELECT pg_advisory_lock(727001)`)
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(727001)`)
	for _, st := range strings.Split(pgSchema(), ";\n") {
		if strings.TrimSpace(st) == "" {
			continue
		}
		if _, err := conn.ExecContext(context.Background(), st); err != nil {
			return nil, fmt.Errorf("schema: %w: %.80s", err, st)
		}
	}
	return db, nil
}

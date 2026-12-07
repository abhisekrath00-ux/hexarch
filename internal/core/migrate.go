package core

import (
	"fmt"
	"strings"
)

// MigrateRow is the row count of one table before and after the copy.
type MigrateRow struct {
	Table    string
	Src, Dst int64
}

// MigrateSQLiteToPG copies every table of a SQLite catalog into a PostgreSQL
// database (created and upgraded to the current schema first). The source is only read.
// It refuses a non-empty target unless force is set, and verifies row counts at the end.
func MigrateSQLiteToPG(srcPath, dstDSN string, force bool, progress func(string, int64)) ([]MigrateRow, error) {
	src, err := OpenDB(srcPath)
	if err != nil {
		return nil, fmt.Errorf("open source: %w", err)
	}
	defer src.Close()
	dst, err := OpenDB(dstDSN)
	if err != nil {
		return nil, fmt.Errorf("open target: %w", err)
	}
	defer dst.Close()
	if !dst.PG {
		return nil, fmt.Errorf("target must be a postgres:// URL")
	}
	var users int64
	dst.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users)
	if users > 0 && !force {
		return nil, fmt.Errorf("target already has %d user(s): use an empty database, or -force to add the missing rows only", users)
	}
	rows, err := src.DB.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE '%_fts%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	var rep []MigrateRow
	for _, t := range tables {
		var exists int
		dst.DB.QueryRow(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='public' AND table_name=$1`, t).Scan(&exists)
		if exists == 0 {
			continue
		}
		cr, err := src.DB.Query(`SELECT name FROM pragma_table_info('` + t + `')`)
		if err != nil {
			return nil, err
		}
		var cols []string
		for cr.Next() {
			var c string
			cr.Scan(&c)
			cols = append(cols, c)
		}
		cr.Close()
		q := make([]string, len(cols))
		ph := make([]string, len(cols))
		for i, c := range cols {
			q[i] = `"` + c + `"`
			ph[i] = fmt.Sprintf("$%d", i+1)
		}
		ins := `INSERT INTO "` + t + `"(` + strings.Join(q, ",") + `) VALUES(` + strings.Join(ph, ",") + `) ON CONFLICT DO NOTHING`
		sr, err := src.DB.Query(`SELECT ` + strings.Join(q, ",") + ` FROM "` + t + `"`)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		tx, err := dst.DB.Begin()
		if err != nil {
			return nil, err
		}
		var n int64
		for sr.Next() {
			vals := make([]any, len(cols))
			ptr := make([]any, len(cols))
			for i := range vals {
				ptr[i] = &vals[i]
			}
			if err := sr.Scan(ptr...); err != nil {
				tx.Rollback()
				return nil, fmt.Errorf("%s: %w", t, err)
			}
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					vals[i] = string(b)
				}
			}
			if _, err := tx.Exec(ins, vals...); err != nil {
				tx.Rollback()
				return nil, fmt.Errorf("%s: %w", t, err)
			}
			n++
		}
		sr.Close()
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		// keep generated keys ahead of the copied ones
		for tbl, col := range serialCol {
			if tbl == t {
				dst.DB.Exec(fmt.Sprintf(`SELECT setval(pg_get_serial_sequence('%s','%s'), COALESCE((SELECT MAX("%s") FROM "%s"),0)+1, false)`, t, col, col, t))
			}
		}
		var sc, dc int64
		src.DB.QueryRow(`SELECT COUNT(*) FROM "` + t + `"`).Scan(&sc)
		dst.DB.QueryRow(`SELECT COUNT(*) FROM "` + t + `"`).Scan(&dc)
		rep = append(rep, MigrateRow{t, sc, dc})
		if progress != nil {
			progress(t, n)
		}
	}
	return rep, nil
}

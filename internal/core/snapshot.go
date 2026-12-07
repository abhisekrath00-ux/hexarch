package core

import (
	"fmt"
	"os"
	"strings"
)

// Config tables carried by a catalog snapshot, with their primary keys. File records are
// not restored from snapshots: the manifests on the disks are authoritative for them.
var snapTables = []struct{ name, pk string }{
	{"roles", "name"}, {"users", "id"}, {"grants", "user_id,project"}, {"api_tokens", "id"}, {"settings", "k"}, {"policies", "id"},
	{"templates", "id"}, {"folders", "path"}, {"bitlocker_keys", "disk_id"}, {"audit", "id"},
	{"ingest_creds", `endpoint,"user"`}, {"saved_searches", "id"}, {"meta", "k"},
}

func qcol(c string) string {
	if strings.EqualFold(c, "user") {
		return `"user"`
	}
	return c
}

// snapshotTo writes a portable snapshot (always a SQLite file, so it restores onto either backend).
func (d *DB) snapshotTo(path string) error {
	if !d.PG {
		_, err := d.Exec(`VACUUM INTO ?`, path)
		return err
	}
	dst, err := OpenDB(path)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, t := range snapTables {
		if err := copyTable(d, dst, t.name, t.pk, false); err != nil {
			return fmt.Errorf("snapshot %s: %w", t.name, err)
		}
	}
	return nil
}

// copyTable copies all rows of a table between two catalogs (upsert on the primary key).
func copyTable(src, dst *DB, table, pk string, onlyKeys bool) error {
	rows, err := src.Query(`SELECT * FROM ` + table)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	qc := make([]string, len(cols))
	var sets []string
	for i, c := range cols {
		qc[i] = qcol(c)
		if !strings.Contains(","+pk+",", ","+qc[i]+",") {
			sets = append(sets, qc[i]+"=excluded."+qc[i])
		}
	}
	ph := make([]string, len(cols))
	for i := range ph {
		ph[i] = "?"
	}
	stmt := `INSERT INTO ` + table + `(` + strings.Join(qc, ",") + `) VALUES(` + strings.Join(ph, ",") + `) ON CONFLICT(` + pk + `) `
	if len(sets) == 0 {
		stmt += `DO NOTHING`
	} else {
		stmt += `DO UPDATE SET ` + strings.Join(sets, ",")
	}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		if onlyKeys && table == "meta" {
			k, _ := vals[0].(string)
			switch k {
			case "keyring", "disk_counter", "set_counter", "doctype_map", "install_id", "seq":
			default:
				continue
			}
		}
		if _, err := dst.Exec(stmt, vals...); err != nil {
			return err
		}
	}
	if dst.PG && !strings.Contains(pk, ",") {
		if col, ok := serialCol[table]; ok {
			dst.Exec(fmt.Sprintf(`SELECT setval(pg_get_serial_sequence('%s','%s'), COALESCE((SELECT max(%s) FROM %s),1))`, table, col, col, table))
		}
	}
	return rows.Err()
}

// importSnapshot restores the config tables from a snapshot file into the live catalog.
func (a *App) importSnapshot(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	src, err := OpenDB(path)
	if err != nil {
		return err
	}
	defer src.Close()
	for _, t := range snapTables {
		if err := copyTable(src, a.DB, t.name, t.pk, true); err != nil {
			a.Log.Printf("restore %s: %v", t.name, err)
		}
	}
	return nil
}

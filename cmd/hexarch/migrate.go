package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/hexmon/hexarch/internal/core"
)

func runMigrateDB(args []string) {
	fs := flag.NewFlagSet("migrate-db", flag.ExitOnError)
	from := fs.String("from", "", "SQLite catalog file (data_dir/catalog.db)")
	to := fs.String("to", os.Getenv("HEXARCH_DATABASE_URL"), "PostgreSQL URL (empty database)")
	force := fs.Bool("force", false, "copy even when the target already holds data (rows with the same key are kept as they are)")
	fs.Parse(args)
	if *from == "" || *to == "" {
		fmt.Println("usage: hexarch migrate-db -from /var/lib/hexarch/catalog.db -to postgres://user:pass@host:5432/hexarch")
		fmt.Println("Stop HexArch first. The SQLite file is only read, never changed. Afterwards set database_url in the config and remove \"database\": \"sqlite\".")
		os.Exit(2)
	}
	if _, err := os.Stat(*from); err != nil {
		fmt.Println("[FAIL] cannot read source:", err)
		os.Exit(1)
	}
	rep, err := core.MigrateSQLiteToPG(*from, *to, *force, func(t string, n int64) { fmt.Printf("  %-22s %d rows\n", t, n) })
	if err != nil {
		fmt.Println("[FAIL]", err)
		os.Exit(1)
	}
	bad := 0
	for _, r := range rep {
		if r.Src != r.Dst {
			bad++
			fmt.Printf("[FAIL] %s: source %d rows, target %d rows\n", r.Table, r.Src, r.Dst)
		}
	}
	if bad > 0 {
		os.Exit(1)
	}
	fmt.Printf("[ ok ] migrated %d tables, row counts match. Now put database_url in the config, restart HexArch and check the dashboard.\n", len(rep))
}

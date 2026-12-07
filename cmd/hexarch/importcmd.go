package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/hexmon/hexarch/internal/core"
)

// runImport: hexarch import -src /mnt/old-drive [-project P] [-keep-folders] [-dry-run]
func runImport(args []string) {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	cfgPath := fs.String("config", envOr("HEXARCH_CONFIG", defaultConfig), "config file")
	src := fs.String("src", "", "folder to import (read only)")
	project := fs.String("project", "", "target project (default: first-level sub-folders are projects)")
	keep := fs.Bool("keep-folders", false, "keep the source sub-folders under the project")
	tags := fs.String("tags", "legacy", "comma separated tags for every file")
	device := fs.String("device", "", "acquisition device")
	dry := fs.Bool("dry-run", false, "only count what would be imported")
	journal := fs.String("journal", "", "resume journal file")
	fs.Parse(args)
	if *src == "" {
		fmt.Println("usage: hexarch import -src FOLDER [-project NAME] [-keep-folders] [-tags a,b] [-dry-run]")
		os.Exit(2)
	}
	a := openApp(*cfgPath)
	defer a.Close()
	a.Start()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var tg []string
	for _, t := range strings.Split(*tags, ",") {
		if t = strings.TrimSpace(t); t != "" {
			tg = append(tg, t)
		}
	}
	res, err := a.ImportTree(ctx, core.ImportReq{Source: *src, Project: *project, Journal: *journal, Tags: tg, KeepFolder: *keep, Device: *device, DryRun: *dry, User: "import",
		Progress: func(done, failed, skipped, bytes int64, cur string) {
			if (done+failed)%25 == 0 {
				fmt.Printf("\r%d files, %s, %d failed, %d resumed  %.60s", done, core.HumanBytes(bytes), failed, skipped, cur)
			}
		}})
	fmt.Printf("\nimported %d files (%s), %d failed, %d skipped (already imported). Journal: %s\n", res.Files, core.HumanBytes(res.Bytes), res.Failed, res.Skipped, res.Journal)
	for i, e := range res.Errors {
		if i >= 20 {
			fmt.Printf("... %d more\n", len(res.Errors)-20)
			break
		}
		fmt.Println("  failed:", e)
	}
	if err != nil {
		fmt.Println("stopped:", err, "(run the same command again to resume)")
		os.Exit(1)
	}
	if res.Failed > 0 {
		os.Exit(1)
	}
}

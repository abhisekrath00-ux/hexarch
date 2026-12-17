package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// openServiceLog opens <config dir>/logs/hexarch.log for append and returns it, or nil when
// the file cannot be opened. A Windows service has no console: the Service Control Manager
// discards stdout and stderr, so without this a failed start leaves no trace at all.
// The file is rotated to hexarch.log.1 once it passes 10 MB.
func openServiceLog(cfgPath string) *os.File {
	dir := filepath.Dir(cfgPath)
	if dir == "" || dir == "." {
		dir = `C:\ProgramData\HexArch`
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil
	}
	path := filepath.Join(logDir, "hexarch.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 10<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	fmt.Fprintf(f, "---- HexArch service log opened ----\n")
	return f
}

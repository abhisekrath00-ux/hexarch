//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"syscall"
)

// diskUsage returns total and free bytes of the filesystem holding path.
func diskUsage(path string) (total, free uint64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(path, &st); err != nil {
		return
	}
	total = st.Blocks * uint64(st.Bsize)
	free = st.Bavail * uint64(st.Bsize)
	return
}

// isMountPoint is true when path is the root of its own filesystem.
func isMountPoint(path string) bool {
	a, err := os.Stat(path)
	if err != nil {
		return false
	}
	b, err := os.Stat(path + "/..")
	if err != nil {
		return false
	}
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return false
	}
	return sa.Dev != sb.Dev || sa.Ino == sb.Ino
}

// FileSystemOf reports the filesystem type under path from /proc/self/mountinfo.
func FileSystemOf(path string) FSInfo {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return classifyFS("")
	}
	abs := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		abs = r
	}
	return classifyFS(parseMountInfo(string(b), abs))
}

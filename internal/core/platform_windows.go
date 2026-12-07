//go:build windows

package core

import (
	"golang.org/x/sys/windows"
)

func diskUsage(path string) (total, free uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	var avail, tot, fr uint64
	if err = windows.GetDiskFreeSpaceEx(p, &avail, &tot, &fr); err != nil {
		return
	}
	return tot, avail, nil
}

// isMountPoint: on Windows archive disks are mounted as folders or drive roots.
// GetVolumePathName returns the mount root for any path inside the volume.
func isMountPoint(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	buf := make([]uint16, 512)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return false
	}
	root := windows.UTF16ToString(buf)
	a := trimSlash(root)
	b := trimSlash(path)
	return equalFoldPath(a, b)
}

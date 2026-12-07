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

// FileSystemOf reports the volume filesystem name (NTFS, exFAT, ReFS ...).
func FileSystemOf(path string) FSInfo {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return classifyFS("")
	}
	root := make([]uint16, 512)
	if err := windows.GetVolumePathName(p, &root[0], uint32(len(root))); err != nil {
		return classifyFS("")
	}
	name := make([]uint16, 64)
	if err := windows.GetVolumeInformation(&root[0], nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
		return classifyFS("")
	}
	return classifyFS(windows.UTF16ToString(name))
}

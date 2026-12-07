package core

import "strings"

// FSInfo describes the filesystem under a disk mount.
type FSInfo struct {
	Type     string `json:"type"`     // as the OS reports it: ntfs3, fuseblk, NTFS, ext4 ...
	NTFS     bool   `json:"ntfs"`     // true when the OS says this is NTFS
	Verified bool   `json:"verified"` // false when the type is only inferred (fuseblk) or unknown
	Note     string `json:"note,omitempty"`
}

// classifyFS turns an OS filesystem name into an FSInfo.
func classifyFS(t string) FSInfo {
	l := strings.ToLower(t)
	switch l {
	case "ntfs", "ntfs3", "ntfs-3g", "fuse.ntfs-3g", "lowntfs-3g", "fuse.lowntfs-3g":
		return FSInfo{Type: t, NTFS: true, Verified: true}
	case "fuseblk":
		return FSInfo{Type: t, NTFS: true, Verified: false, Note: "FUSE block device: usually ntfs-3g, but exFAT also reports this"}
	case "":
		return FSInfo{Type: "unknown", Note: "filesystem type could not be read"}
	}
	return FSInfo{Type: t, Note: "not NTFS"}
}

// parseMountInfo returns the filesystem type of the longest mount point that holds path.
// Input is the content of /proc/self/mountinfo.
func parseMountInfo(mi, path string) string {
	best, bestLen := "", -1
	for _, line := range strings.Split(mi, "\n") {
		f := strings.Fields(line)
		sep := -1
		for i, x := range f {
			if x == "-" {
				sep = i
				break
			}
		}
		if sep < 0 || len(f) < sep+2 || len(f) < 5 {
			continue
		}
		mp := unescapeMount(f[4])
		if path == mp || strings.HasPrefix(path, strings.TrimRight(mp, "/")+"/") || mp == "/" {
			if len(mp) > bestLen {
				best, bestLen = f[sep+1], len(mp)
			}
		}
	}
	return best
}

func unescapeMount(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// policy values of setting filesystem_policy
const (
	FSPolicyNTFS = "ntfs" // initialize only NTFS disks (default)
	FSPolicyAny  = "any"
)

// CheckFS applies the filesystem policy. It returns the info and an error when the policy forbids the disk.
func (a *App) CheckFS(path string) (FSInfo, error) {
	fi := FileSystemOf(path)
	if a.Cfg.AllowNonMountpoint || a.DB.Setting("filesystem_policy") == FSPolicyAny {
		return fi, nil
	}
	if !fi.NTFS {
		return fi, &fsErr{fi}
	}
	return fi, nil
}

type fsErr struct{ fi FSInfo }

func (e *fsErr) Error() string {
	return "this disk is formatted as " + e.fi.Type + ". HexArch requires NTFS so that every disk can be read on any Windows PC. Format the disk as NTFS (see docs/WINDOWS-NTFS.md) or set filesystem_policy to \"any\" in Settings"
}

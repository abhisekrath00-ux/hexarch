package core

import (
	"os/exec"
	"runtime"
)

// hookCommand runs a configured shell command (mount, fence, alert hooks): sh on Unix,
// PowerShell on Windows. The command text is always administrator-supplied configuration.
func hookCommand(cmd string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", cmd)
	}
	return exec.Command("sh", "-c", cmd)
}

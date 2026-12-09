//go:build windows

package proc

import "os/exec"

// ConfigureCmd prepares a child command on Windows.
func ConfigureCmd(_ *exec.Cmd) {}

func killProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

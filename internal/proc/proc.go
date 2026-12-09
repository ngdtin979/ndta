// Package proc tracks spawned child processes so Ctrl+C kills entire process trees.
package proc

import (
	"os/exec"
	"sync"
)

var (
	mu       sync.Mutex
	children = make(map[*exec.Cmd]struct{})
)

// Register records a running child command.
func Register(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	mu.Lock()
	children[cmd] = struct{}{}
	mu.Unlock()
}

// Unregister removes a finished child command.
func Unregister(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	mu.Lock()
	delete(children, cmd)
	mu.Unlock()
}

// KillCmd forcefully terminates a single child command and its process group.
func KillCmd(cmd *exec.Cmd) {
	killProcess(cmd)
}

// KillAll forcefully terminates all tracked child commands immediately.
func KillAll() {
	mu.Lock()
	snapshot := make([]*exec.Cmd, 0, len(children))
	for cmd := range children {
		snapshot = append(snapshot, cmd)
	}
	mu.Unlock()

	for _, cmd := range snapshot {
		killProcess(cmd)
	}
}

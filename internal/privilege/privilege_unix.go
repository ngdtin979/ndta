//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package privilege

import (
	"fmt"
	"os"
)

func RequireRoot() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("ngdtin979agent must be run with sudo (euid=%d); use: sudo ngdtin979agent", os.Geteuid())
	}
	return nil
}

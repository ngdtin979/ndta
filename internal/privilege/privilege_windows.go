//go:build windows

package privilege

import "fmt"

func RequireRoot() error {
	return fmt.Errorf("ngdtin979agent requires an elevated administrator shell on Windows")
}

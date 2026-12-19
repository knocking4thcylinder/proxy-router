//go:build !windows

package tun

import (
	"fmt"
	"os"
	"strings"
)

// RequireRoot fails with a helpful message when not running as root.
func RequireRoot() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("TUN mode needs root to create the interface and routes; run: sudo %s", strings.Join(os.Args, " "))
	}
	return nil
}

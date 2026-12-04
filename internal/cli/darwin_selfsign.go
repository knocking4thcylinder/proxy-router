//go:build darwin

package cli

import (
	"os"
	"os/exec"
)

// Gatekeeper can SIGKILL an unsigned local build at exec ("Forced quit" in
// the shell) once the file identity changes (a root cp during
// "proxy-router restart" swaps the inode). Ad-hoc sign at startup so every
// install path (restart/update/cp) keeps executing instead of being killed.
func init() {
	_ = os.Chmod(os.Args[0], 0755)
	_ = exec.Command("codesign", "-f", "-s", "-", os.Args[0]).Run()
}

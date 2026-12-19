//go:build linux && cgo && !atlas && !gpui

package cli

import "os/exec"

// A plain Go build can use a separately installed Atlas from PATH.
// Never implicitly trust a sibling of an executable in a shared directory.
func atlasPath(_ string) (string, error) {
	return exec.LookPath("proxy-router-atlas")
}

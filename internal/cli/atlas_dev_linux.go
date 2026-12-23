//go:build linux && cgo && gpui && !atlas

package cli

import (
	"os/exec"
	"path/filepath"
)

// Only explicit development builds load a separate, adjacent executable.
func atlasPath(exe string) (string, error) {
	return filepath.Join(filepath.Dir(exe), "proxy-router-atlas"), nil
}

func panelAvailable(exe string) bool {
	path, _ := atlasPath(exe)
	_, err := exec.LookPath(path)
	return err == nil
}

//go:build linux && cgo && gpui && !atlas

package cli

import "path/filepath"

// Only explicit development builds load a separate, adjacent executable.
func atlasPath(exe string) (string, error) {
	return filepath.Join(filepath.Dir(exe), "proxy-router-atlas"), nil
}

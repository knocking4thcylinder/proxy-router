//go:build !winui

package cli

import "path/filepath"

func atlasPath(exe string) (string, error) {
	return filepath.Join(filepath.Dir(exe), "atlas", "Atlas.exe"), nil
}

//go:build winui

package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Keep the UI and bridge together across single-executable updates.
//
//go:embed atlas-winui.zip
var atlasBundle []byte

func atlasPath(_ string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	base := filepath.Join(cache, "proxy-router", "atlas")
	dest := filepath.Join(base, fmt.Sprintf("%x", sha256.Sum256(atlasBundle)))
	ui := filepath.Join(dest, "Atlas.exe")
	if _, err := os.Stat(ui); err == nil {
		return ui, nil
	}
	z, err := zip.NewReader(bytes.NewReader(atlasBundle), int64(len(atlasBundle)))
	if err != nil {
		return "", err
	}
	if _, err = fs.Stat(z, "Atlas.exe"); err != nil {
		return "", fmt.Errorf("incomplete WinUI bundle: %w", err)
	}
	if err = os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(base, ".extract-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err = os.CopyFS(tmp, z); err != nil {
		return "", err
	}
	// A simultaneous launcher may have already published the same build.
	if err = os.Rename(tmp, dest); err != nil {
		if _, statErr := os.Stat(ui); statErr != nil {
			return "", err
		}
	}
	return ui, nil
}

//go:build linux && cgo && atlas

package cli

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"io"
	"os"
	"path/filepath"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

//go:embed atlas-linux.bin
var atlasBundle []byte

func panelAvailable(string) bool { return true }

func atlasPath(_ string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return cacheAtlas(filepath.Join(cache, "proxy-router", "atlas", "proxy-router-atlas"), atlasBundle)
}

// Reuse one cache slot across nightlies. Atomic replacement also leaves any
// already running panel on its original executable until it exits.
func cacheAtlas(path string, bundle []byte) (string, error) {
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() &&
		info.Mode().Perm() == 0700 && info.Size() == int64(len(bundle)) {
		if f, err := os.Open(path); err == nil {
			h := sha256.New()
			_, err = io.Copy(h, f)
			f.Close()
			want := sha256.Sum256(bundle)
			if err == nil && bytes.Equal(h.Sum(nil), want[:]) {
				return path, nil
			}
		}
	}
	return path, config.WriteFileAtomic(path, bundle, 0700)
}

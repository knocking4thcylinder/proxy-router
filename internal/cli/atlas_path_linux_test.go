//go:build linux && cgo && !atlas && !gpui

package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGPUIDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "proxy-router-atlas")
	if err := os.WriteFile(path, nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	exe := filepath.Join(dir, "proxy-router")
	if _, err := atlasPath(exe); !errors.Is(err, exec.ErrNotFound) || panelAvailable(exe) {
		t.Fatalf("unexpected sibling lookup: %v", err)
	}
	t.Setenv("PATH", dir)
	if got, err := atlasPath(exe); err != nil || got != path || nativePanel == nil || !panelAvailable(exe) {
		t.Fatalf("default Atlas lookup returned %q, %v", got, err)
	}
}

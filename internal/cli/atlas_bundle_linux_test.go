//go:build linux && cgo && atlas

package cli

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAtlasLinuxBundle(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	path, err := atlasPath("/unused/proxy-router")
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}
	if arch, ok := want[runtime.GOARCH]; ok && f.Machine != arch {
		t.Fatalf("bundled %s for %s", f.Machine, runtime.GOARCH)
	}
	// The panel exits before touching the display on EOF. This also checks
	// that the dynamic loader can resolve the packaged executable.
	if out, err := exec.Command(path).CombinedOutput(); err != nil {
		t.Fatalf("launch %s: %v: %s", path, err, out)
	}
	if nativePanel == nil || !trayMenuEvents {
		t.Fatal("Atlas is not registered as the tray panel")
	}
}

func TestAtlasLinuxCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "atlas", "proxy-router-atlas")
	install := func(bundle string) os.FileInfo {
		t.Helper()
		if _, err := cacheAtlas(path, []byte(bundle)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, []byte(bundle)) {
			t.Fatalf("cached %q: %v", data, err)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0700 {
			t.Fatalf("cache permissions: %v %v", info, err)
		}
		return info
	}
	first := install("one")
	if !os.SameFile(first, install("one")) {
		t.Error("unchanged panel was re-extracted")
	}
	install("two")
	if err := os.WriteFile(path, []byte("bad"), 0700); err != nil {
		t.Fatal(err)
	}
	install("two")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	install("two")
}

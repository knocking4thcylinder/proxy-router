//go:build darwin && cgo

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLegacyTrayExec(t *testing.T) {
	const key = "PROXY_ROUTER_TEST_LEGACY_EXEC"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(key) == "1" {
		if !legacyTrayExec(info) {
			t.Fatal("missed in-place exec of the newly published binary")
		}
		return
	}
	if legacyTrayExec(info) {
		t.Fatal("fresh process mistaken for an in-place update")
	}

	// Reproduce the old updater's ordering without starting AppKit. The
	// shell's PID predates the new inode and survives exec into the test.
	target := filepath.Join(t.TempDir(), "proxy-router")
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-ec", `
		cat "$1" > "$2.tmp"
		chmod 700 "$2.tmp"
		mv "$2.tmp" "$2"
		exec "$2" -test.run='^TestLegacyTrayExec$'
	`, "upgrade", exe, target)
	cmd.Env = append(os.Environ(), key+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("legacy upgrade: %v: %s", err, out)
	}
}

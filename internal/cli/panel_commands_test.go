//go:build cgo && (linux || darwin)

package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAntigravityCommandPicker(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".t3/tools/antigravity-acp", runtime.GOOS+"-"+runtime.GOARCH, "versions/123456789")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "antigravity")
	if err := os.WriteFile(path, []byte("\xcf\xfa\xed\xfetest"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(home, "agy")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "script"), []byte("#!/usr/bin/env python"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "data"), []byte("\x7fELF"), 0600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(dir) + "/"
	next := filepath.Join(root, "new-version", "antigravity")
	if err := os.MkdirAll(filepath.Dir(next), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("\xcf\xfa\xed\xfetest"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{filepath.Join(home, "antigravity"), filepath.Join(dir, "helper"), filepath.Join(home, ".t3/tools/another/versions/123/antigravity"), filepath.Join(root, "antigravity")} {
		if commandMatcher(other) != other {
			t.Fatalf("unrelated command grouped: %s", other)
		}
	}
	commands := commandsIn(append(managedCommandDirs(home), home, "."))
	if len(commands) != 1 || commands[0].Process != root || commands[0].Name != "Antigravity CLI · T3" {
		t.Fatal(commands)
	}
	if commandMatcher(next) != root || commandLabel(root) != "Antigravity CLI · T3" || !isCommandMatcher(root) {
		t.Fatalf("updated command lost its CLI route: %s", root)
	}
}

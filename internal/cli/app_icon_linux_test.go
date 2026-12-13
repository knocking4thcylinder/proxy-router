//go:build linux && cgo

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopIconsFromLaunchers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_DATA_DIRS", filepath.Join(dir, "other"))
	write := func(name string, b []byte) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	img, _ := trayIcons.ReadFile("icons/on.png")
	write("icons/hicolor/64x64/apps/launch.png", img)
	write("applications/org.example.Launch.desktop", []byte("[Desktop Entry]\nName=Test App\nExec=\"/opt/Test App/launch-binary\" %U\nIcon=launch\n[Desktop Action new]\nIcon=other\n"))
	write("applications/another.desktop", []byte("[Desktop Entry]\nIcon="+filepath.Join(dir, "absolute.png")+"\n"))
	write("absolute.png", img)
	write("applications/hidden.desktop", []byte("[Desktop Entry]\nName=Hidden\nNoDisplay=true\nExec=hidden\n"))
	write("applications/shared.desktop", []byte("[Desktop Entry]\nName=Shared runtime\nExec=flatpak run example\n"))
	apps := indexDesktopApps()
	if len(apps.list) != 1 || apps.list[0] != (desktopApp{"Test App", "launch-binary"}) {
		t.Fatalf("unexpected picker entries: %+v", apps.list)
	}
	for _, proc := range []string{"launch-binary", "/opt/Test App/launch-binary", "another"} {
		if got := apps.icon(proc); got == nil || !bytes.Equal(got.Content(), img) {
			t.Errorf("missing desktop icon for %s", proc)
		}
	}
	if apps.icon("unknown-executable-12345") != nil {
		t.Fatal("unexpected icon for unknown executable")
	}
}

//go:build darwin && cgo

package cli

import (
	"bytes"
	"image/png"
	"testing"
)

func TestDesktopIconFromBundle(t *testing.T) {
	for _, name := range []string{"TextEdit", "/System/Applications/TextEdit.app/", "/System/Applications/TextEdit.app/Contents/MacOS/TextEdit"} {
		img := desktopIcon(name)
		if img == nil {
			t.Fatalf("missing icon for %q", name)
		}
		if _, err := png.Decode(bytes.NewReader(img.Content())); err != nil {
			t.Fatal(err)
		}
	}
	if desktopIcon("unknown-executable-12345") != nil {
		t.Fatal("unexpected icon for unknown executable")
	}
}

func TestInstalledMacApps(t *testing.T) {
	for _, app := range listDesktopApps() {
		if app.Process == "/System/Applications/TextEdit.app/" && app.Name != "" {
			return
		}
	}
	t.Fatal("installed applications missing TextEdit")
}

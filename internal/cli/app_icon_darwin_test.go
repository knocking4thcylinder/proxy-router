//go:build darwin && cgo

package cli

import "testing"

func TestInstalledMacApps(t *testing.T) {
	for _, app := range listDesktopApps() {
		if app.Process == "/System/Applications/TextEdit.app/" && app.Name != "" {
			return
		}
	}
	t.Fatal("installed applications missing TextEdit")
}

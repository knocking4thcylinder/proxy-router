//go:build cgo && linux && wayland && !x11

package cli

import "fyne.io/fyne/v2"

// A Wayland-only build has no X11 window to set taskbar hints on.
func skipPanelTaskbar(fyne.Window) {}

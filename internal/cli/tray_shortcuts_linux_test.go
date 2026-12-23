package cli

import (
	"os"
	"path/filepath"
	"testing"

	"fyne.io/systray"
)

func TestTrayMenuModifier(t *testing.T) {
	for _, key := range []string{
		"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION",
		"HYPRLAND_INSTANCE_SIGNATURE", "SWAYSOCK", "I3SOCK", "NIRI_SOCKET", "BSPWM_SOCKET",
		"MODKEY", "PROXY_ROUTER_TRAY_MOD", "DISPLAY", "WAYLAND_DISPLAY",
	} {
		t.Setenv(key, "")
	}
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	instance := filepath.Join(dir, "hypr", "test")
	if err := os.MkdirAll(instance, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instance, "hyprland.lock"), []byte("123\nwayland-1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key, value string
		want       systray.KeyModifier
	}{
		{"XDG_CURRENT_DESKTOP", "KDE", systray.KeyModifierControl},
		{"XDG_CURRENT_DESKTOP", "ubuntu:GNOME", systray.KeyModifierControl},
		{"XDG_CURRENT_DESKTOP", "GNOME:i3", 0},
		{"XDG_SESSION_DESKTOP", "Hyprland", 0},
		{"DESKTOP_SESSION", "niri", 0},
		{"SWAYSOCK", "/tmp/sway.sock", 0},
		{"I3SOCK", "/tmp/i3.sock", 0},
		{"MODKEY", "Mod4", 0},
		{"PROXY_ROUTER_TRAY_MOD", "Alt", 0},
		{"WAYLAND_DISPLAY", "wayland-1", 0},
		{"WAYLAND_DISPLAY", "wayland-2", systray.KeyModifierControl},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if got := trayMenuModifier(); got != tc.want {
				t.Fatalf("menu modifier = %d, want %d", got, tc.want)
			}
		})
	}
}

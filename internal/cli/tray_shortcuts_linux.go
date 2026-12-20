package cli

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fyne.io/systray"
)

// The tray runs before GPUI. Share its desktop list and check session
// markers without launching the panel or querying compositor bindings.
//
//go:embed tiling-desktops.txt
var tilingDesktops string

func trayMenuModifier() systray.KeyModifier {
	desktops := strings.Fields(tilingDesktops)
	for _, key := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION"} {
		for part := range strings.SplitSeq(os.Getenv(key), ":") {
			if slices.Contains(desktops, strings.ToLower(part)) {
				return 0
			}
		}
	}
	for _, key := range []string{"HYPRLAND_INSTANCE_SIGNATURE", "SWAYSOCK", "I3SOCK", "NIRI_SOCKET", "BSPWM_SOCKET"} {
		if os.Getenv(key) != "" {
			return 0
		}
	}
	if trayTilingDisplay() {
		return 0
	}
	for _, key := range []string{"PROXY_ROUTER_TRAY_MOD", "MODKEY"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
		case "super", "mod4", "meta", "alt", "mod1":
			return 0
		case "ctrl", "control":
			return systray.KeyModifierControl
		}
	}
	return systray.KeyModifierControl
}

// Login items may only inherit display information. Match the panel's
// Hyprland display lookup and use the i3 root property on X11.
func trayTilingDisplay() bool {
	if display := os.Getenv("WAYLAND_DISPLAY"); display != "" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(dir) {
			return false
		}
		root := filepath.Join(dir, "hypr")
		instances, _ := os.ReadDir(root)
		for _, instance := range instances {
			lock, err := os.ReadFile(filepath.Join(root, instance.Name(), "hyprland.lock"))
			lines := strings.SplitN(string(lock), "\n", 3)
			if err == nil && len(lines) > 1 && lines[1] == filepath.Base(display) {
				return true
			}
		}
	} else if os.Getenv("DISPLAY") != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		out, err := exec.CommandContext(ctx, "xprop", "-root", "-notype", "I3_SOCKET_PATH").Output()
		return err == nil && strings.HasPrefix(string(out), `I3_SOCKET_PATH = "/`)
	}
	return false
}

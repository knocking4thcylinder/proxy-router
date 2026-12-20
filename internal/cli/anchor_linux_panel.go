//go:build cgo && linux

package cli

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Atlas needs the desktop's native Wayland session for keyboard focus and
// dismissal, and a valid X11 display/authority for X11 fallback popups.
func preparePanelProcess() {
	preparePanelDisplay(panelSessionEnvironment)
}

func preparePanelDisplay(session func() []string) {
	display, auth := os.Getenv("DISPLAY"), os.Getenv("XAUTHORITY")
	_, err := os.Stat(auth)
	missingAuth := auth == "" || os.IsNotExist(err)
	name := os.Getenv("WAYLAND_DISPLAY")
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	needWayland := os.Getenv("XDG_SESSION_TYPE") != "x11" && (name == "" || (filepath.Base(name) == name && filepath.IsAbs(runtime) && !livePanelSocket(filepath.Join(runtime, name))))
	if display == "" || missingAuth || needWayland {
		env := session()
		if needWayland {
			restorePanelWayland(display, env)
		}
		if display == "" {
			display = panelSessionDisplay(os.Getenv("WAYLAND_DISPLAY"), env)
			if display == "" {
				return
			}
			_ = os.Setenv("DISPLAY", display)
		}
		if path := panelXAuthority(display, env); missingAuth && path != "" {
			_ = os.Setenv("XAUTHORITY", path)
		}
	}
}

func livePanelSocket(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}
	conn, err := net.DialTimeout("unix", path, 100*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func sameDisplay(a, b string) bool { return strings.TrimSuffix(a, ".0") == strings.TrimSuffix(b, ".0") }

// A tray launched from a tty can inherit the user bus without a compositor.
// Only adopt the user's current socket for a matching local desktop. Never
// redirect an SSH-forwarded display or a nested session to another desktop.
func restorePanelWayland(display string, env []string) {
	if display != "" && !sameDisplay(display, panelSessionDisplay("", env)) {
		return
	}
	if kind := panelSessionValue(env, "XDG_SESSION_TYPE"); kind != "" && kind != "wayland" {
		return
	}
	dir := panelSessionValue(env, "XDG_RUNTIME_DIR")
	if local := os.Getenv("XDG_RUNTIME_DIR"); local != "" {
		if dir != "" && dir != local {
			return
		}
		dir = local
	}
	name := panelSessionValue(env, "WAYLAND_DISPLAY")
	if !filepath.IsAbs(dir) || name == "" {
		return
	}
	socket := filepath.Join(dir, filepath.Base(name))
	// libwayland accepts both a socket name and an absolute socket path.
	if name != filepath.Base(name) && name != socket {
		return
	}
	if !livePanelSocket(socket) {
		return
	}
	_ = os.Setenv("XDG_RUNTIME_DIR", dir)
	_ = os.Setenv("WAYLAND_DISPLAY", name)
	_ = os.Setenv("XDG_SESSION_TYPE", "wayland")
}

// A tray started outside Plasma can receive clicks over the user bus without
// inheriting any display variables. KWin also replaces its authority file
// after logout. Query the current session when launching the panel child.
func panelSessionEnvironment() []string {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	manager := conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1")
	var env []string
	if err := manager.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0,
		"org.freedesktop.systemd1.Manager", "Environment").Store(&env); err != nil {
		return nil
	}
	return env
}

// Only adopt a local X display for the same desktop session. A nested
// Wayland compositor can share the user bus with the main desktop.
func panelSessionDisplay(wayland string, env []string) string {
	display := panelSessionValue(env, "DISPLAY")
	current := panelSessionValue(env, "WAYLAND_DISPLAY")
	if !strings.HasPrefix(display, ":") || (wayland != "" && wayland != current) {
		return ""
	}
	return display
}

// Only use the session's authority file for the display it belongs to.
func panelXAuthority(display string, env []string) string {
	current := panelSessionValue(env, "DISPLAY")
	path := panelSessionValue(env, "XAUTHORITY")
	if sameDisplay(current, display) && path != "" {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func panelSessionValue(env []string, name string) string {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return value
		}
	}
	return ""
}

//go:build cgo && linux

package cli

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPanelXAuthority(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "xauth_current")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		env  []string
		want string
	}{
		{"current login", []string{"XAUTHORITY=" + path, "DISPLAY=:0"}, path},
		{"another display", []string{"DISPLAY=:1", "XAUTHORITY=" + path}, ""},
		{"no display", []string{"XAUTHORITY=" + path}, ""},
		{"missing file", []string{"DISPLAY=:0", "XAUTHORITY=" + path + ".old"}, ""},
		{"directory", []string{"DISPLAY=:0", "XAUTHORITY=" + dir}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := panelXAuthority(":0", tt.env); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPreparePanelDisplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "xauth_kwin")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	plasma := []string{"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-0", "XAUTHORITY=" + path}
	stale := filepath.Join(dir, "previous-login")
	for _, tc := range []struct {
		name, display, wayland, auth string
		session                      []string
		wantDisplay, wantAuth        string
	}{
		{"tray started outside Plasma", "", "", "", plasma, ":0", path},
		{"missing X display", "", "wayland-0", "", plasma, ":0", path},
		{"missing authority", ":0", "", "", plasma, ":0", path},
		{"stale authority", ":0", "", stale, plasma, ":0", path},
		{"working display", ":1", "", path, nil, ":1", path},
		{"different X display", ":1", "", "", plasma, ":1", ""},
		{"different Wayland session", "", "wayland-1", "", plasma, "", ""},
		{"Wayland only", "", "wayland-0", "", []string{"WAYLAND_DISPLAY=wayland-0"}, "", ""},
		{"remote display", "", "", "", []string{"DISPLAY=localhost:10.0"}, "", ""},
		{"no session", "", "", "", nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", dir)
			t.Setenv("XDG_SESSION_TYPE", "")
			t.Setenv("DISPLAY", tc.display)
			t.Setenv("WAYLAND_DISPLAY", tc.wayland)
			t.Setenv("XAUTHORITY", tc.auth)
			preparePanelDisplay(func() []string { return tc.session })
			for key, want := range map[string]string{
				"DISPLAY": tc.wantDisplay, "XAUTHORITY": tc.wantAuth,
				"WAYLAND_DISPLAY": tc.wayland,
			} {
				if got := os.Getenv(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestRestorePanelWayland(t *testing.T) {
	dir, err := os.MkdirTemp("", "wl-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "wayland-0"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	auth := filepath.Join(dir, "authority")
	if err := os.WriteFile(auth, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, display, runtime, localType, sessionType, socket string
		want                                                   bool
	}{
		{"tty tray", "", dir, "tty", "wayland", "wayland-0", true},
		{"absolute socket", "", dir, "tty", "wayland", filepath.Join(dir, "wayland-0"), true},
		{"session supplies runtime", "", "", "", "wayland", "wayland-0", true},
		{"working Xwayland display", ":0", dir, "", "", "wayland-0", true},
		{"other X server", ":1", dir, "", "wayland", "wayland-0", false},
		{"forwarded X11", "localhost:10.0", dir, "tty", "wayland", "wayland-0", false},
		{"explicit X11", ":0", dir, "x11", "wayland", "wayland-0", false},
		{"X11 desktop", "", dir, "tty", "x11", "wayland-0", false},
		{"different runtime", "", dir + "/other", "tty", "wayland", "wayland-0", false},
		{"stale socket", "", dir, "tty", "wayland", "wayland-1", false},
		{"regular file", "", dir, "tty", "wayland", "authority", false},
		{"path traversal", "", dir, "tty", "wayland", "other/../wayland-0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISPLAY", tc.display)
			t.Setenv("XDG_RUNTIME_DIR", tc.runtime)
			t.Setenv("XDG_SESSION_TYPE", tc.localType)
			t.Setenv("WAYLAND_DISPLAY", "")
			t.Setenv("XAUTHORITY", auth)
			preparePanelDisplay(func() []string {
				return []string{"DISPLAY=:0", "XDG_RUNTIME_DIR=" + dir, "XDG_SESSION_TYPE=" + tc.sessionType, "WAYLAND_DISPLAY=" + tc.socket}
			})
			want, kind, runtimeDir := "", tc.localType, tc.runtime
			if tc.want {
				want, kind, runtimeDir = tc.socket, "wayland", dir
			}
			for k, v := range map[string]string{"WAYLAND_DISPLAY": want, "XDG_SESSION_TYPE": kind, "XDG_RUNTIME_DIR": runtimeDir} {
				if got := os.Getenv(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func TestRestorePanelWaylandStale(t *testing.T) {
	dir, err := os.MkdirTemp("", "wl-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	bind := func(name string) *net.UnixListener {
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		l.SetUnlinkOnClose(false)
		return l
	}
	bind("wayland-old").Close()
	live := bind("wayland-new")
	defer live.Close()
	t.Setenv("DISPLAY", ":0.0")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("XDG_SESSION_TYPE", "tty")
	t.Setenv("WAYLAND_DISPLAY", "wayland-old")
	t.Setenv("XAUTHORITY", "")
	preparePanelDisplay(func() []string {
		return []string{"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-new", "XDG_RUNTIME_DIR=" + dir}
	})
	if os.Getenv("WAYLAND_DISPLAY") != "wayland-new" {
		t.Fatal("did not recover from stale Wayland socket")
	}
}

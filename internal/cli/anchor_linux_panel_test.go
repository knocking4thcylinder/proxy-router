//go:build cgo && linux

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPanelPositionFollowsTrayPanelEdge(t *testing.T) {
	const (
		pw, ph = 340, 400
		mw, mh = 1920, 1080
	)
	tests := []struct {
		name string
		a    panelAnchor
		x, y int
	}{
		{"bottom bar opens above and clamps right", panelAnchor{1850, 1070}, 1574, 646},
		{"top bar opens below", panelAnchor{960, 10}, 790, 34},
		{"left bar opens right", panelAnchor{10, 500}, 34, 300},
		{"right bar opens left", panelAnchor{1910, 500}, 1546, 300},
		{"elsewhere opens above", panelAnchor{960, 540}, 790, 116},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x, y := panelPosition(tt.a, pw, ph, 0, 0, mw, mh)
			if x != tt.x || y != tt.y {
				t.Fatalf("panelPosition(%v) = %d,%d, want %d,%d", tt.a, x, y, tt.x, tt.y)
			}
		})
	}
}

func TestPanelPositionClampsToMonitor(t *testing.T) {
	// A panel wider and taller than the monitor still starts at the margin.
	x, y := panelPosition(panelAnchor{150, 150}, 340, 400, 0, 0, 300, 300)
	if x != margin || y != margin {
		t.Fatalf("small monitor: got %d,%d, want %d,%d", x, y, margin, margin)
	}
}

func TestPanelPositionUsesClickMonitorOrigin(t *testing.T) {
	// The second monitor starts at x=1920; the panel follows it there.
	x, y := panelPosition(panelAnchor{2800, 1070}, 340, 400, 1920, 0, 1920, 1080)
	if x != 2630 || y != 646 {
		t.Fatalf("second monitor: got %d,%d, want 2630,646", x, y)
	}
}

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
		name, display, wayland, auth        string
		session                             []string
		wantDisplay, wantAuth, wantPlatform string
	}{
		{"tray started outside Plasma", "", "", "", plasma, ":0", path, "x11"},
		{"missing X display", "", "wayland-0", "", plasma, ":0", path, "x11"},
		{"missing authority", ":0", "", "", plasma, ":0", path, "x11"},
		{"stale authority", ":0", "", stale, plasma, ":0", path, "x11"},
		{"working display", ":1", "", path, nil, ":1", path, "x11"},
		{"different X display", ":1", "", "", plasma, ":1", "", "x11"},
		{"different Wayland session", "", "wayland-1", "", plasma, "", "", ""},
		{"Wayland only", "", "wayland-0", "", []string{"WAYLAND_DISPLAY=wayland-0"}, "", "", ""},
		{"remote display", "", "", "", []string{"DISPLAY=localhost:10.0"}, "", "", ""},
		{"no session", "", "", "", nil, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISPLAY", tc.display)
			t.Setenv("WAYLAND_DISPLAY", tc.wayland)
			t.Setenv("XAUTHORITY", tc.auth)
			t.Setenv("FYNE_PLATFORM", "")
			preparePanelDisplay(func() []string { return tc.session })
			for key, want := range map[string]string{
				"DISPLAY": tc.wantDisplay, "XAUTHORITY": tc.wantAuth,
				"FYNE_PLATFORM": tc.wantPlatform, "WAYLAND_DISPLAY": tc.wayland,
			} {
				if got := os.Getenv(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

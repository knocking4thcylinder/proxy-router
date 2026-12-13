//go:build cgo && (linux || darwin)

package cli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
)

func TestHomeServerRow(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	m := trayModel{selName: "YouTube без рекламы | Авто", selGroup: "ALL VPN", auto: true}
	p := &panel{results: map[string]engine.PingResult{"best": {Latency: 100 * time.Millisecond}}}
	for _, tc := range []struct {
		label  string
		result engine.PingResult
		want   string
	}{
		{"pending", engine.PingResult{}, "…"},
		{"measured", engine.PingResult{Speed: 262500, Latency: 529 * time.Millisecond}, "2.1"},
		{"latency", engine.PingResult{Latency: 529 * time.Millisecond}, "529"},
		{"speed failure", engine.PingResult{SpeedErr: engine.ErrStalled, Latency: 529 * time.Millisecond}, "stalled"},
		{"timeout", engine.PingResult{Err: errors.New("timeout")}, "timeout"},
	} {
		if tc.label != "pending" {
			p.results[pingKey(m.selGroup, m.selName)] = tc.result
		}
		row := p.serverRow(m)
		if row.MinSize().Width > panelWidth-54 {
			t.Errorf("%s width %v", tc.label, row.MinSize())
		}
		markup := test.RenderObjectToMarkup(row)
		for _, want := range []string{m.selName, "ALL VPN · Auto-switch", tc.want} {
			if !strings.Contains(markup, want) {
				t.Fatalf("%s missing %s: %s", tc.label, want, markup)
			}
		}
	}
}

func TestSettingsLayout(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	p := &panel{t: &tray{dir: t.TempDir()}}
	m := trayModel{selName: "test", auto: true, autostart: true, addrs: []trayAddr{
		{label: "SOCKS5", addr: "127.0.0.1:10808"},
		{label: "HTTP", addr: "127.0.0.1:10809"},
	}}
	obj := p.settings(m)
	if obj.MinSize().Width > panelWidth {
		t.Errorf("width %v", obj.MinSize())
	}
	markup := test.RenderObjectToMarkup(obj)
	for _, want := range []string{"Auto-switch", "127.0.0.1:10808", "127.0.0.1:10809", "Start tray at login", "Routing rules", "Config folder", "App updates", "Edit", "Open", "Check", version()} {
		if !strings.Contains(markup, want) {
			t.Errorf("missing settings item %q", want)
		}
	}
}

func TestSettingsActionTargets(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	calls := 0
	row := settingsAction(theme.DocumentIcon(), theme.ColorNameDisabled, "Config file", "config.yaml", "Edit", func() { calls++ })
	w := test.NewWindow(row)
	defer w.Close()
	w.SetPadded(false)
	w.Resize(fyne.NewSize(panelWidth-32, row.MinSize().Height))
	for i, x := range []float32{48, panelWidth - 32 - 37} {
		test.TapCanvas(w.Canvas(), fyne.NewPos(x, row.MinSize().Height/2))
		if calls != i+1 {
			t.Fatalf("tap at x=%v: got %d calls, want %d", x, calls, i+1)
		}
	}
}

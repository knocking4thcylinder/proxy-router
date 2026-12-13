//go:build cgo && (linux || darwin)

package cli

import (
	"context"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/knocking4thcylinder/proxy-router/internal/update"
)

// The panel and tray are separate processes. This check only fetches
// metadata for the channel used by the manual install action.
type panelRelease struct {
	checking bool
	checked  time.Time
	latest   string
}

func (r panelRelease) due() bool {
	return !r.checking && update.IsRelease(version()) && time.Since(r.checked) >= 15*time.Minute
}

func panelLatest(client *update.Client, channel string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var rel *update.Release
	var err error
	if channel == update.NightlyChannel {
		rel, err = client.Nightly(ctx)
	} else {
		rel, err = client.Latest(ctx)
	}
	if err != nil {
		return ""
	}
	return rel.Version()
}

func (p *panel) checkRelease() {
	if p.release.checking {
		return
	}
	p.release.checking = true
	p.shown = ""
	go func() {
		latest := panelLatest(update.NewClient(), buildChannel())
		fyne.Do(func() {
			p.release = panelRelease{latest: latest, checked: time.Now()}
			p.shown = ""
			if p.page == "settings" {
				p.refresh()
			}
		})
	}()
}

func (p *panel) updateRow(m trayModel) fyne.CanvasObject {
	r := p.release
	icon, ink := theme.ViewRefreshIcon(), theme.ColorNameDisabled
	title, sub, action := "App updates", version(), "Check"
	install := r.latest != "" && update.Compare(r.latest, version()) > 0
	switch {
	case m.busy:
		title = m.status
	case r.checking:
		title = "Checking for updates…"
	case install:
		title, sub, action = "Update available", r.latest, "Install"
		icon, ink = theme.DownloadIcon(), theme.ColorNameHyperlink
	case r.latest != "":
		title = "Up to date"
	case !r.checked.IsZero():
		title, action = "Check failed", "Retry"
	}
	if m.actionErr != "" {
		sub = firstLine(m.actionErr)
	}
	var run func()
	if !m.busy && !r.checking {
		run = func() {
			if install {
				p.t.manualUpdate(m.outdated)
			} else {
				p.checkRelease()
			}
			p.refresh()
		}
	}
	return settingsAction(icon, ink, title, sub, action, run)
}

//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"image/color"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
)

func uptime(start time.Time) string {
	if start.IsZero() {
		return ""
	}
	n := max(0, int(time.Since(start).Seconds()))
	return fmt.Sprintf("%02d:%02d:%02d", n/3600, n/60%60, n%60)
}

// fitText preserves the end of long names, where providers often put a
// server number. A canvas.Text otherwise widens the entire popover.
func fitText(s string, width, size float32, fg color.Color, bold bool) fyne.CanvasObject {
	t := txt(s, size, fg, bold, false)
	if t.MinSize().Width <= width {
		return t
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	set := func(n int) { t.Text = string(r[:n-n/3]) + "…" + string(r[len(r)-n/3:]) }
	for lo+1 < hi {
		mid := (lo + hi) / 2
		set(mid)
		if t.MinSize().Width <= width {
			lo = mid
		} else {
			hi = mid
		}
	}
	set(lo)
	return t
}

func (p *panel) backHeader(title string) fyne.CanvasObject {
	return container.NewHBox(newTap(pad(9, 9, 10, 12, imageOf(theme.NavigateBackIcon(), 20)), func() { p.show("home") }), txt(title, 17, pText, true, false))
}

func (p *panel) home(m trayModel, st runStatus, live bool) fyne.CanvasObject {
	status, detail, accent := "Disconnected", "", pMute
	switch {
	case m.busy:
		status = m.status
	case live && st.State == "waiting":
		status, detail, accent = "Waiting", st.Waiting, pWarn
	case live:
		status, detail, accent = "Connected", uptime(st.Started), pAccInk
	case m.connected:
		status, accent = "Starting…", pAccInk
	case m.configErr != "":
		status, detail, accent = "Can't connect", firstLine(m.configErr), pBad
	}
	action := "Connect"
	if m.connected {
		action = "Disconnect"
	}
	if m.configErr != "" && !m.connected {
		action = "Edit config"
	}
	if m.foreground {
		action = "In terminal"
	} else if m.busy {
		action = "Working…"
	}
	header := container.NewHBox(iconImage("icons/on.png", 23), gap(8), txt("Proxy Router", 14, pText, true, false), layout.NewSpacer(), newTap(pad(9, 9, 10, 4, imageOf(theme.SettingsIcon(), 19)), func() { p.show("settings") }))
	line := container.NewHBox(container.NewCenter(dot(accent, 8)), gap(9), fitText(status, 168, 14, pText, true))
	if detail != "" {
		line.Add(gap(10))
		line.Add(fitText(detail, 108, 12, pMute, false))
	}
	dialImage := "icons/dial-off.png"
	if m.connected || live {
		dialImage = "icons/dial.png"
	}
	face := container.NewVBox(container.NewCenter(iconImage("icons/power.png", 49)), gap(10), container.NewCenter(txt(action, 15, color.White, true, false)))
	dial := newTap(container.NewStack(iconImage(dialImage, 184), container.NewCenter(face)), func() {
		switch {
		case m.busy, m.foreground:
			return
		case m.connected:
			p.t.run("Disconnecting…", m.needRoot, "stop")
		case m.configErr != "":
			openText(filepath.Join(p.t.dir, "config.yaml"))
		default:
			p.t.run("Connecting…", m.needRoot, "start", modeFlag(m.tun))
		}
		p.refresh()
	})
	body := container.NewVBox(header, gap(6), container.NewCenter(line), gap(10), container.NewCenter(dial), gap(15))
	if m.actionErr != "" {
		body.Add(p.actionErrBanner(m))
		body.Add(gap(10))
	}
	body.Add(newTap(rounded(pCard, pLine, 13, pad(12, 12, 11, 11, p.serverRow(m))), func() { p.show("servers") }))
	if !m.foreground {
		body.Add(gap(12))
		body.Add(rounded(pInset, pNone, 12, pad(4, 4, 4, 4, p.modeSwitch(m))))
	}
	return pad(13, 16, 16, 16, body)
}

func (p *panel) serverRow(m trayModel) fyne.CanvasObject {
	if m.selName == "" {
		return container.NewHBox(txt("Choose a server", 14, pText, true, false), layout.NewSpacer(), imageOf(theme.NavigateNextIcon(), 16))
	}
	flag, name := panelLabel(m.selName)
	sub := m.selGroup + " · Change server"
	if m.auto || m.autoSet {
		sub = m.selGroup + " · Auto-switch"
	}
	right := container.NewHBox(container.NewCenter(p.latency(m.selGroup, m.selName, 11)), gap(7), imageOf(theme.NavigateNextIcon(), 16))
	width := max(80, 244-right.MinSize().Width)
	return container.NewHBox(container.NewCenter(imageBytes(flagIcon(flag), 23)), gap(10), container.NewVBox(fitText(name, width, 13.5, pText, true), gap(2), fitText(sub, width, 11.5, pMute, false)), layout.NewSpacer(), right)
}

func (p *panel) settings(m trayModel) fyne.CanvasObject {
	body := container.NewVBox(p.backHeader("Settings"), gap(12), rounded(pCard, pLine, 12, pad(14, 14, 12, 12, p.switches(m))))
	add := func(label string, f func()) { body.Add(gap(9)); body.Add(button(label, pText, f)) }
	for _, a := range m.addrs {
		add("Copy "+a.label+"  "+a.addr, func() {
			if err := copyText(a.addr); err != nil {
				notify("Couldn't copy the address", err.Error())
			}
		})
	}
	add("Show log", func() { openText(logPath(p.t.dir)) })
	add("Open configuration folder", func() { openFolder(p.t.dir) })
	return pad(10, 16, 14, 14, body)
}

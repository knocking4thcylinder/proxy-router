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
	"strings"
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

func configErrorTarget(dir, errMsg string) (action, path string, isFolder bool) {
	switch {
	case strings.Contains(errMsg, "state.json"):
		return "Edit state", filepath.Join(dir, "state.json"), false
	case strings.Contains(errMsg, "config.yaml"):
		return "Edit config", filepath.Join(dir, "config.yaml"), false
	default:
		return "Open folder", dir, true
	}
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
	errAction, errTarget, errIsFolder := configErrorTarget(p.t.dir, m.configErr)
	if m.configErr != "" && !m.connected {
		action = errAction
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
			if errIsFolder {
				openFolder(errTarget)
			} else {
				openText(errTarget)
			}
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

func sectionLabel(s string) fyne.CanvasObject {
	return pad(0, 0, 4, 0, txt(s, 10.5, pDim, true, false))
}

func settingsCard(rows ...fyne.CanvasObject) fyne.CanvasObject {
	var items []fyne.CanvasObject
	for _, r := range rows {
		if r == nil {
			continue
		}
		if len(items) > 0 {
			items = append(items, pad(0, 0, 12, 12, hline()))
		}
		items = append(items, r)
	}
	return rounded(pCard, pLine, 12, container.NewVBox(items...))
}

func settingsRow(icon fyne.Resource, iconColor fyne.ThemeColorName, title, sub string, right fyne.CanvasObject, f func()) fyne.CanvasObject {
	var rightW float32
	if right != nil {
		rightW = right.MinSize().Width
	}
	width := max(80, 240-rightW)
	text := container.NewVBox(fitText(title, width, 13, pText, true))
	if sub != "" {
		text.Add(gap(1))
		text.Add(fitText(sub, width, 11, pMute, false))
	}
	left := container.NewHBox(container.NewCenter(tintedIcon(icon, iconColor, 17)), gap(10), container.NewCenter(text))
	row := container.NewBorder(nil, nil, left, container.NewCenter(right))
	return newTap(pad(10, 10, 12, 12, row), f)
}

func (p *panel) copyProxyAddr(addr string) {
	if err := copyText(addr); err != nil {
		notify("Couldn't copy the address", err.Error())
		return
	}
	p.mu.Lock()
	p.copiedAddr = addr
	p.copiedSeq++
	seq := p.copiedSeq
	p.mu.Unlock()
	p.refresh()
	time.AfterFunc(1500*time.Millisecond, func() {
		p.mu.Lock()
		changed := p.copiedSeq == seq && p.copiedAddr != ""
		if changed {
			p.copiedAddr = ""
		}
		p.mu.Unlock()
		if changed {
			p.queueRefresh()
		}
	})
}

func (p *panel) settings(m trayModel) fyne.CanvasObject {
	head := p.backHeader("Settings")
	title, sub := "Update app and services", version()
	if m.busy {
		title = m.status
	}
	if m.actionErr != "" {
		sub = firstLine(m.actionErr)
	}
	body := container.NewVBox(
		head,
		gap(6),
		settingsCard(settingsRow(theme.DownloadIcon(), theme.ColorNameHyperlink, title, sub, imageOf(theme.NavigateNextIcon(), 16), func() {
			if !m.busy {
				p.t.manualUpdate(m.outdated)
				p.refresh()
			}
		})),
		gap(12),
		sectionLabel("FAILOVER"),
		gap(5),
		rounded(pCard, pLine, 12, pad(11, 11, 12, 12, p.switches(m))),
	)

	p.mu.Lock()
	copied := p.copiedAddr
	p.mu.Unlock()

	if len(m.addrs) > 0 {
		var rows []fyne.CanvasObject
		for _, a := range m.addrs {
			right := container.NewHBox(
				txt(a.addr, 12, pAccInk, false, true),
				gap(8),
				tintedIcon(theme.ContentCopyIcon(), theme.ColorNameHyperlink, 15),
			)
			if copied == a.addr {
				right = container.NewHBox(
					txt("Copied", 11.5, pGood, true, false),
					gap(6),
					tintedIcon(theme.ConfirmIcon(), theme.ColorNameSuccess, 15),
				)
			}
			row := container.NewBorder(nil, nil, txt(a.label, 13, pText, true, false), right)
			rows = append(rows, newTap(pad(10, 10, 12, 12, row), func() { p.copyProxyAddr(a.addr) }))
		}
		body.Add(gap(12))
		body.Add(sectionLabel("LOCAL PROXIES"))
		body.Add(gap(5))
		body.Add(settingsCard(rows...))
	}

	var sysRows []fyne.CanvasObject
	if m.outdated && !m.foreground {
		sysRows = append(sysRows, settingsRow(
			theme.WarningIcon(), theme.ColorNameWarning,
			"Update service", "Restart with this build",
			imageOf(theme.NavigateNextIcon(), 16),
			func() {
				if !m.busy {
					p.t.run("Restarting…", m.needRoot || m.tun, "restart")
					p.refresh()
				}
			},
		))
	}
	sysRows = append(sysRows,
		settingsRow(
			theme.ComputerIcon(), theme.ColorNameDisabled,
			"Start tray at login", "Launch menu icon automatically",
			toggleSwitch(m.autostart),
			func() {
				if p.t.exe == "" {
					return
				}
				if err := setTrayAutostart(!m.autostart, p.t.exe, p.t.dir); err != nil {
					notify("Couldn't change login item", err.Error())
					return
				}
				p.shown = ""
				p.refresh()
			},
		),
		settingsRow(
			theme.ListIcon(), theme.ColorNameDisabled,
			"Routing rules", "Edit domain & IP rules",
			imageOf(theme.NavigateNextIcon(), 16),
			func() {
				path := filepath.Join(p.t.dir, "routing.yaml")
				if e, err := loadFromDir(p.t.dir); err == nil {
					path = e.cfg.RulesPath()
				}
				openText(path)
			},
		),
		settingsRow(
			theme.DocumentIcon(), theme.ColorNameDisabled,
			"Config file", "Edit config.yaml",
			imageOf(theme.NavigateNextIcon(), 16),
			func() { openText(filepath.Join(p.t.dir, "config.yaml")) },
		),
		settingsRow(
			theme.FileTextIcon(), theme.ColorNameDisabled,
			"Service log", "Open proxy-router.log",
			imageOf(theme.NavigateNextIcon(), 16),
			func() { openText(logPath(p.t.dir)) },
		),
		settingsRow(
			theme.FolderOpenIcon(), theme.ColorNameDisabled,
			"Config folder", "Reveal configuration files",
			imageOf(theme.NavigateNextIcon(), 16),
			func() { openFolder(p.t.dir) },
		),
	)

	body.Add(gap(12))
	body.Add(sectionLabel("SYSTEM & FILES"))
	body.Add(gap(5))
	body.Add(settingsCard(sysRows...))
	return pad(10, 16, 14, 14, body)
}

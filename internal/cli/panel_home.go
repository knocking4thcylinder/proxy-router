//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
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
	body.Add(newTap(pad(10, 10, 6, 6, p.serverRow(m)), func() { p.show("servers") }))
	if !m.foreground {
		body.Add(gap(12))
		body.Add(rounded(pInset, pNone, 12, pad(4, 4, 4, 4, p.modeSwitch(m))))
	}
	return pad(13, 16, 16, 16, body)
}

func (p *panel) serverRow(m trayModel) fyne.CanvasObject {
	if m.selName == "" {
		return container.NewHBox(txt("Choose a server", 14, pText, true, false), layout.NewSpacer(), panelChevron())
	}
	const width = panelWidth - 2*(16+6)
	flag, name := panelLabel(m.selName)
	icon := panelGlyph("globe", "M22 12a10 10 0 1 1-20 0a10 10 0 1 1 20 0M16 12a4 10 0 1 1-8 0a4 10 0 1 1 8 0M3 9h18M3 15h18", pMute, 17)
	if flag != "" {
		icon = imageBytes(flagIcon(flag), 17)
	}
	title := container.NewHBox(icon, gap(7), fitText(name, width-17-7-6-14, 13.5, pText, true),
		layout.NewSpacer(), gap(6), panelChevron())

	sub := m.selGroup + " · Change server"
	if m.auto || m.autoSet {
		sub = m.selGroup + " · Auto-switch"
	}
	detail := p.serverStats(m.selGroup, m.selName)
	detail.Objects = append([]fyne.CanvasObject{
		fitText(sub, width-detail.MinSize().Width-8, 10.5, pMute, false), gap(8), layout.NewSpacer(),
	}, detail.Objects...)
	return container.NewVBox(title, gap(6), detail)
}

func panelChevron() fyne.CanvasObject {
	return panelGlyph("next", "M9 5l7 7-7 7", pMute, 14)
}

func panelGlyph(name, path string, fg color.Color, size float32) fyne.CanvasObject {
	c := color.NRGBAModel.Convert(fg).(color.NRGBA)
	ink := fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B)
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path d="%s" fill="none" stroke="#%s" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`, path, ink)
	img := canvas.NewImageFromResource(fyne.NewStaticResource(name+ink+".svg", []byte(svg)))
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(size, size))
	return img
}

func serverMetric(icon fyne.CanvasObject, value string) *fyne.Container {
	number, unit, _ := strings.Cut(value, " ")
	return container.NewHBox(icon, gap(3), txt(number, 10.5, pText, true, false), gap(3), txt(unit, 10, pMute, false, false))
}

func (p *panel) serverStats(group, name string) *fyne.Container {
	const download = "M12 3v13m-5-5 5 5 5-5M4 17v3h16v-3"
	r, ok := p.result(group, name)
	switch {
	case !ok:
		return container.NewHBox(txt("…", 10.5, pDim, false, false))
	case r.Err != nil:
		return container.NewHBox(txt(failure(r.Err), 10.5, pBad, false, false))
	}
	pulse := panelGlyph("pulse", "M2 12h5l3-9 4 18 3-9h5", p.latencyColor(r.Latency), 13)
	latency := serverMetric(pulse, fmt.Sprintf("%d ms", r.Latency.Milliseconds()))
	var speed fyne.CanvasObject
	switch {
	case r.Speed > 0:
		speed = serverMetric(panelGlyph("download", download, speedColor(r.Speed), 13), speedText(r.Speed))
	case r.SpeedErr != nil:
		speed = container.NewHBox(panelGlyph("download", download, pBad, 13), gap(3), txt(speedNote(r.SpeedErr), 10.5, pBad, false, false))
	default:
		return latency
	}
	return container.NewHBox(speed, gap(10), layout.NewSpacer(), latency)
}

func settingsSection(title string, rows ...fyne.CanvasObject) fyne.CanvasObject {
	label := pad(0, 0, 0, 10, txt(title, 10.5, pDim, true, false))
	rule := container.NewVBox(layout.NewSpacer(), hline(), layout.NewSpacer())
	header := container.NewBorder(nil, nil, label, nil, rule)
	return container.NewVBox(gap(10), pad(0, 2, 6, 6, header), container.NewVBox(rows...))
}

func settingsRow(icon fyne.Resource, iconColor fyne.ThemeColorName, title, sub string, right fyne.CanvasObject, f func()) fyne.CanvasObject {
	row := settingsContent(tintedIcon(icon, iconColor, 17), title, sub, right)
	return newTap(pad(9, 9, 6, 6, row), f)
}

func settingsContent(icon fyne.CanvasObject, title, sub string, right fyne.CanvasObject) fyne.CanvasObject {
	const width = panelWidth - 2*(16+6)
	top := container.NewHBox(icon, gap(7),
		fitText(title, width-17-7-6-right.MinSize().Width, 13.5, pText, true),
		layout.NewSpacer(), gap(6), right)
	return container.NewVBox(top, gap(3), fitText(sub, width, 10.5, pMute, false))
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
	body := container.NewVBox(head, settingsSection("FAILOVER", pad(10, 10, 6, 6, p.switches(m))))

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
			rows = append(rows, newTap(pad(10, 10, 6, 6, row), func() { p.copyProxyAddr(a.addr) }))
		}
		body.Add(settingsSection("LOCAL PROXIES", rows...))
	}

	var sysRows []fyne.CanvasObject
	if m.outdated && !m.foreground {
		sysRows = append(sysRows, settingsRow(
			theme.WarningIcon(), theme.ColorNameWarning,
			"Update service", "Restart with this build",
			panelChevron(),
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
			panelChevron(),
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
			panelChevron(),
			func() { openText(filepath.Join(p.t.dir, "config.yaml")) },
		),
		settingsRow(
			theme.FileTextIcon(), theme.ColorNameDisabled,
			"Service log", "Open proxy-router.log",
			panelChevron(),
			func() { openText(logPath(p.t.dir)) },
		),
		settingsRow(
			theme.FolderOpenIcon(), theme.ColorNameDisabled,
			"Config folder", "Reveal configuration files",
			panelChevron(),
			func() { openFolder(p.t.dir) },
		),
		p.updateRow(m),
	)

	body.Add(settingsSection("SYSTEM & FILES", sysRows...))
	return pad(10, 16, 16, 16, body)
}

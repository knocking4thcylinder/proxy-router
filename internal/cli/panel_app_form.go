//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

type appMatch struct {
	label, sub, field, example, hint, path string
}

var (
	domainMatch  = appMatch{"Domain", "A website and its subdomains", "Domain name", "example.com", "Includes all subdomains.", "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M2 12h20M12 2C6 7 6 17 12 22 18 17 18 7 12 2"}
	processMatch = appMatch{"Executable", "A desktop app or process", "Executable name or path", "Telegram", "Matches the process opening the connection.", "M4 5l7 7-7 7M12 19h8"}
	ipMatch      = appMatch{"IP or subnet", "A specific destination or network", "Destination IP or subnet", "203.0.113.0/24", "Matches IPv4 or IPv6 addresses and CIDR subnets.", "M3 4h18v6H3zM3 14h18v6H3zM7 7h1M7 17h1"}
)

func (m appMatch) icon(size float32) fyne.CanvasObject {
	return panelGlyph("app-"+m.label, m.path, pAccInk, size)
}

type appRouteDraft struct {
	kind   appMatch
	value  string
	target appTarget
}

func (d appRouteDraft) edit() (appRouteEdit, error) {
	value := strings.TrimSpace(d.value)
	var edit appRouteEdit
	switch d.kind {
	case domainMatch:
		host, err := config.AppDomain(value)
		if err != nil {
			return edit, err
		}
		edit.name, edit.route.Domain = "domain:"+host, host
	case ipMatch:
		ip, err := config.AppIP(value)
		if err != nil {
			return edit, err
		}
		edit.name, edit.route.IP = "ip:"+ip, ip
	case processMatch:
		if value == "" || strings.ContainsAny(value, "\r\n\x00") {
			return edit, fmt.Errorf("Enter an executable name or path")
		}
		// Xray matches a directory prefix when a path ends in a slash.
		if runtime.GOOS == "darwin" && strings.HasPrefix(value, "/") && strings.HasSuffix(value, ".app") {
			value += "/"
		}
		edit.name, edit.route.Process = "process:"+value, value
	default:
		return edit, fmt.Errorf("Choose a match type")
	}
	d.target.apply(&edit.route)
	return edit, nil
}

func (p *panel) customApp() fyne.CanvasObject {
	d := p.appDraft
	if d == nil {
		d = &appRouteDraft{kind: domainMatch}
	}
	var options []fyne.CanvasObject
	for _, m := range []appMatch{domainMatch, processMatch, ipMatch} {
		active := m == d.kind
		bg, fg := pNone, pText
		radio := container.NewStack(dot(pDim, 15), container.NewCenter(dot(pCard, 11)))
		if active {
			bg, fg = pAccSoft, pAccInk
			radio = container.NewStack(dot(pAcc, 15), container.NewCenter(dot(pText, 7)))
		}
		desc := container.NewVBox(txt(m.label, 13, fg, true, false), gap(2), fitText(m.sub, 216, 11, pMute, false))
		line := container.NewHBox(m.icon(20), gap(11), desc, layout.NewSpacer(), container.NewCenter(radio))
		options = append(options, newTap(rounded(bg, pNone, 10, pad(12, 12, 12, 13, line)), func() {
			if active {
				return
			}
			d.kind, d.value = m, ""
			p.show("customApp")
		}))
	}
	entry := widget.NewEntry()
	entry.SetPlaceHolder(d.kind.example)
	entry.SetText(d.value)
	hint := widget.NewLabel(d.kind.hint)
	hint.Wrapping = fyne.TextWrapWord
	hint.SizeName = theme.SizeNameCaptionText
	hint.Importance = widget.LowImportance
	entry.OnChanged = func(s string) {
		d.value = s
		hint.Importance = widget.LowImportance
		hint.SetText(d.kind.hint)
	}
	var r config.AppRoute
	d.target.apply(&r)
	pick := func() { p.pickAppServer(appRouteEdit{"Choose route", r}) }
	action := "Choose route"
	var dest fyne.CanvasObject = txt("Select…", 12, pMute, false, false)
	if r.Server != "" || r.Direct {
		action = "Add route"
		dest = appDestination(r, 193)
	}
	choose := newTap(rounded(pCard, pNone, 12, pad(14, 14, 12, 12, container.NewHBox(txt("Route", 13, pText, true, false), layout.NewSpacer(), dest, gap(6), panelChevron()))), pick)
	submit := func() {
		edit, err := d.edit()
		if err == nil {
			if d.target == (appTarget{}) {
				pick()
				return
			}
			err = edit.save(p.t.dir)
		}
		if err != nil {
			hint.Importance = widget.DangerImportance
			hint.SetText(err.Error())
			return
		}
		p.show("apps")
	}
	entry.OnSubmitted = func(string) { submit() }
	save := newTap(rounded(pAcc, pNone, 10, pad(12, 12, 0, 0, container.NewCenter(txt(action, 13, pText, true, false)))), submit)
	form := container.NewVBox(appHeading("MATCH BY"), appCard(options...), gap(17), txt(d.kind.field, 13, pText, true, false), gap(8),
		rounded(pInset, pLine, 10, pad(3, 3, 6, 6, entry)), hint, gap(8), choose, gap(14), save)
	return pad(10, 12, 16, 16, container.NewVBox(p.backHeader("Add route"), gap(9), container.NewGridWrap(fyne.NewSize(panelWidth-32, 482), container.NewVScroll(form))))
}

//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"image/color"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

type appRouteEdit struct {
	name  string
	route config.AppRoute
}

func (e appRouteEdit) title() string {
	switch {
	case e.route.Domain != "":
		return e.route.Domain
	case e.route.Process != "":
		return e.route.Process
	case e.route.IP != "":
		return e.route.IP
	}
	return e.name
}

func (p *panel) pickAppServer(edit appRouteEdit) {
	p.appEdit = &edit
	p.show("appServer")
}

// Recheck the exact server on commit. A subscription may have refreshed
// while the picker was open. Never touch global selection or auto-switch.
func (e appRouteEdit) save(dir string) error {
	routes, err := config.LoadAppRoutes(dir)
	if err != nil {
		return err
	}
	if e.route.Server != "" {
		state, err := config.LoadState(dir)
		if err != nil {
			return err
		}
		if _, ok := e.route.Resolve(state.Entries()); !ok {
			return fmt.Errorf("server missing or duplicated in %s", e.route.Group)
		}
	}
	if !e.route.Direct && e.route.Server == "" {
		delete(routes, e.name)
	} else {
		routes[e.name] = e.route
	}
	return routes.Save(dir)
}

// An empty target follows the default. Direct never uses a reserved server
// name, so a subscription entry called "Direct" still works normally.
type appTarget struct {
	serverID
	direct bool
}

func (t appTarget) apply(r *config.AppRoute) {
	r.Group, r.Server, r.Direct = t.Group, t.Name, t.direct
}

func (p *panel) chooseAppTarget(t appTarget) {
	edit := *p.appEdit
	t.apply(&edit.route)
	if err := edit.save(p.t.dir); err != nil {
		notify("Couldn’t save app route", err.Error())
		return
	}
	p.show("apps")
}

func appHeading(label string) fyne.CanvasObject {
	return pad(0, 8, 3, 0, txt(label, 10.5, pMute, true, false))
}

func appCard(rows ...fyne.CanvasObject) fyne.CanvasObject {
	box := container.NewVBox()
	for i, row := range rows {
		if i > 0 {
			box.Add(pad(0, 0, 45, 12, hline()))
		}
		box.Add(row)
	}
	return rounded(pCard, pNone, 14, box)
}

func appDirectIcon() fyne.CanvasObject {
	return panelGlyph("direct", "M4 12h16m-7-7 7 7-7 7", pGood, 18)
}

func appDestination(r config.AppRoute, width float32) fyne.CanvasObject {
	if r.Direct {
		return container.NewHBox(appDirectIcon(), gap(5), txt("Direct", 12, pGood, false, false))
	}
	if r.Server == "" {
		return txt("Default", 12, pMute, false, false)
	}
	flag, label := panelLabel(r.Server)
	return container.NewHBox(imageBytes(flagIcon(flag), 17), gap(6), fitText(label, width-23, 12, pAccInk, false))
}

// Only the user panel reads local desktop metadata. Never persist icons
// in the routing configuration or ask the privileged daemon to load them.
func (p *panel) processIcon(process string, fallback fyne.CanvasObject) fyne.CanvasObject {
	if p.appIcons == nil {
		p.appIcons = make(map[string]fyne.Resource)
	}
	if res, ok := p.appIcons[process]; ok {
		if res == nil {
			return fallback
		}
		img := canvas.NewImageFromResource(res)
		img.FillMode = canvas.ImageFillContain
		return img
	}
	box := container.NewStack(fallback)
	go func() {
		res := desktopIcon(process)
		fyne.Do(func() {
			p.appIcons[process] = res
			if res != nil {
				img := canvas.NewImageFromResource(res)
				img.FillMode = canvas.ImageFillContain
				box.Objects = []fyne.CanvasObject{img}
				box.Refresh()
			}
		})
	}()
	return box
}

var quickServices = []string{"Gemini", "YouTube", "ChatGPT", "Claude", "Discord", "Telegram"}

func serviceIcon(name string) fyne.CanvasObject {
	if slices.Contains(quickServices, name) {
		return iconImage("icons/app-"+strings.ToLower(name)+".png", 24)
	}
	colors := []color.NRGBA{pAccInk, pGood, hexColor("#8bc3ff"), hexColor("#ffb995"), hexColor("#f29fcb")}
	ink := colors[int(name[0])%len(colors)]
	return rounded(color.NRGBA{R: ink.R, G: ink.G, B: ink.B, A: 30}, pNone, 7, container.NewCenter(txt(strings.ToUpper(name[:1]), 14, ink, true, false)))
}

func (p *panel) appRow(edit appRouteEdit, entries []config.Entry) fyne.CanvasObject {
	r := edit.route
	assigned := r.Direct || r.Server != ""
	dest := appDestination(r, 118)
	if r.Server != "" {
		if _, ok := r.Resolve(entries); !ok {
			dest = container.NewVBox(txt("Blocked", 12, pBad, true, false), fitText(r.Server, 118, 10.5, pMute, false))
		}
	}
	var icon fyne.CanvasObject
	width := 224 - dest.MinSize().Width
	if assigned {
		width -= 24
	}
	var title fyne.CanvasObject = fitText(edit.title(), width, 13, pText, true)
	switch {
	case r.Domain != "", r.Process != "", r.IP != "":
		kind := domainMatch
		if r.Process != "" {
			kind = processMatch
			if isCommandMatcher(r.Process) {
				kind = commandMatch
			}
		} else if r.IP != "" {
			kind = ipMatch
		}
		icon = rounded(pSeg, pNone, 7, container.NewCenter(kind.icon(16)))
		if r.Process != "" {
			if kind == processMatch {
				icon = p.processIcon(r.Process, icon)
			}
			title = fitText(p.processLabel(r.Process), width, 13, pText, true)
		}
		title = container.NewVBox(title, gap(2), txt(kind.label, 10.5, pMute, false, false))
	default:
		icon = serviceIcon(edit.name)
	}
	row := container.NewHBox(container.NewCenter(container.NewGridWrap(fyne.NewSize(25, 25), icon)), gap(9), container.NewCenter(title), layout.NewSpacer(), gap(6), container.NewCenter(dest))
	var remove fyne.CanvasObject
	if assigned {
		trash := panelGlyph("trash", "M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7", pMute, 17)
		remove = newTap(pad(0, 0, 10, 12, container.NewCenter(trash)), func() { p.confirmDeleteRule(edit) })
	} else {
		row.Add(gap(5))
		row.Add(panelChevron())
	}
	open := newTap(pad(0, 0, 12, 8, row), func() { p.pickAppServer(edit) })
	return container.NewGridWrap(fyne.NewSize(panelWidth-32, 57), container.NewBorder(nil, nil, nil, remove, open))
}

func (p *panel) confirmDeleteRule(edit appRouteEdit) {
	title := edit.title()
	if edit.route.Process != "" {
		title = p.processLabel(edit.route.Process)
	}
	var popup *widget.PopUp
	cancel := button("Cancel", pText, func() { popup.Hide() })
	remove := button("Delete", pBad, func() {
		popup.Hide()
		if err := edit.remove(p.t.dir); err != nil {
			notify("Couldn’t delete rule", err.Error())
		}
		p.show("apps")
	})
	content := container.NewVBox(txt("Delete rule?", 16, pText, true, false), gap(12),
		fitText(title, 245, 13, pAccInk, true), gap(6),
		txt("Traffic will follow your remaining rules", 12, pMute, false, false),
		txt("and default route.", 12, pMute, false, false), gap(16),
		container.NewGridWithColumns(2, pad(0, 0, 0, 4, cancel), pad(0, 0, 4, 0, remove)))
	popup = widget.NewModalPopUp(pad(16, 16, 16, 16, content), p.win.Canvas())
	popup.Show()
}

// A refresh or another editor may have changed the rule during confirmation.
func (e appRouteEdit) remove(dir string) error {
	routes, err := config.LoadAppRoutes(dir)
	if err != nil {
		return err
	}
	if routes[e.name] != e.route {
		return fmt.Errorf("The rule changed. Check it and try again.")
	}
	delete(routes, e.name)
	return routes.Save(dir)
}

func appStatus(tun bool, st runStatus, routes config.AppRoutes) (string, color.Color) {
	switch {
	case st.Mode == "proxy" || st.Mode == "" && !tun:
		return "Switch to All traffic", pWarn
	case st.Mode != "tun" || st.State != "running":
		return "Routes paused", pMute
	case st.AppRevision == "":
		return "Restart the service", pWarn
	case st.AppRevision != routes.Revision():
		return "Waiting for reload", pWarn
	case st.BlockedApps > 0:
		return fmt.Sprintf("%d blocked", st.BlockedApps), pBad
	default:
		return "Routes loaded", pGood
	}
}

func (p *panel) appRoutes(tun bool, st runStatus) fyne.CanvasObject {
	add := newTap(rounded(pAccSoft, pNone, 9, pad(7, 7, 10, 10, txt("+ Add", 12, pAccInk, true, false))), func() { p.show("customApp") })
	head := container.NewHBox(p.backHeader("App routing"), layout.NewSpacer(), add)
	body := container.NewVBox(head, gap(10))
	routes, err := config.LoadAppRoutes(p.t.dir)
	if err != nil {
		label := widget.NewLabel(err.Error())
		label.Wrapping = fyne.TextWrapWord
		body.Add(label)
		body.Add(button("Edit routes file", pAccInk, func() { openText(filepath.Join(p.t.dir, config.AppRoutesFile)) }))
		return pad(10, 16, 16, 16, body)
	}
	state, err := config.LoadState(p.t.dir)
	var entries []config.Entry
	var selected string
	if err == nil {
		entries = state.Entries()
		if cur, ok := state.Current(); ok {
			selected = cur.Server.Name
		}
	}
	var assigned, defaults []fyne.CanvasObject
	hasExecutable := false
	for _, name := range slices.Sorted(maps.Keys(routes)) {
		r := routes[name]
		assigned = append(assigned, p.appRow(appRouteEdit{name, r}, entries))
		hasExecutable = hasExecutable || r.Process != ""
	}
	for _, name := range quickServices {
		if _, ok := routes[name]; !ok {
			defaults = append(defaults, p.appRow(appRouteEdit{name: name}, entries))
		}
	}
	rows := container.NewVBox()
	for _, section := range []struct {
		title string
		rows  []fyne.CanvasObject
	}{{"ASSIGNED", assigned}, {"USING DEFAULT", defaults}} {
		if len(section.rows) > 0 {
			rows.Add(appHeading(fmt.Sprintf("%s   %d", section.title, len(section.rows))))
			rows.Add(appCard(section.rows...))
			rows.Add(gap(18))
		}
	}
	if runtime.GOOS == "linux" && st.Service && st.Mode == "tun" && hasExecutable {
		rows.Add(txt("Linux service permissions can prevent", 11, pWarn, false, false))
		rows.Add(txt("executable matching. Use domains if possible.", 11, pWarn, false, false))
	}
	rows.Add(txt("Manual routing rules take priority.", 11, pMute, false, false))
	rows.Add(txt("Reloading can interrupt open connections.", 11, pMute, false, false))
	body.Add(container.NewGridWrap(fyne.NewSize(panelWidth-32, 446), container.NewVScroll(rows)))
	body.Add(hline())
	status, ink := appStatus(tun, st, routes)
	left := container.NewHBox(container.NewCenter(dot(ink, 7)), gap(6), txt(status, 11, ink, true, false))
	label := "Default · " + appDefault(p.t.dir, selected)
	right := newTap(container.NewHBox(fitText(label, 140, 11, pAccInk, true), gap(4), panelChevron()), func() { p.show("servers") })
	body.Add(pad(12, 0, 2, 0, container.NewHBox(left, layout.NewSpacer(), right)))
	return pad(10, 14, 16, 16, body)
}

// Follow default removes the app override, including when routing.yaml
// specifies a different fallback from the globally selected server.
func appDefault(dir, selected string) string {
	if cfg, err := config.Load(dir); err == nil {
		if rules, err := config.LoadRules(cfg.RulesPath()); err == nil && rules.Default != "proxy" {
			return rules.Default
		}
	}
	if selected == "" {
		return "No server"
	}
	_, label := panelLabel(selected)
	return label
}

func (v *serverPicker) appChoices() fyne.CanvasObject {
	p := v.p
	r := p.appEdit.route
	choice := func(icon fyne.CanvasObject, label, detail string, active bool, ink color.NRGBA, target appTarget) fyne.CanvasObject {
		bg, fg := pNone, pText
		if active {
			bg, fg = pAccSoft, ink
		}
		line := container.NewHBox(icon, gap(12), container.NewVBox(txt(label, 13, fg, true, false), gap(2), fitText(detail, 221, 11, pMute, false)), layout.NewSpacer())
		if active {
			line.Add(panelGlyph("check", "M4 13l5 5L20 6", ink, 17))
		}
		return newTap(rounded(bg, pNone, 11, pad(10, 10, 12, 12, line)), func() { p.chooseAppTarget(target) })
	}
	var rows []fyne.CanvasObject
	if p.appDraft == nil || r.Direct || r.Server != "" {
		glyph := panelGlyph("routes", "M4 5h4c5 0 3 14 8 14h4m-3-3 3 3-3 3M4 19h4c5 0 3-14 8-14h4m-3-3 3 3-3 3", pAccInk, 18)
		rows = append(rows, choice(glyph, "Follow default", "Currently "+v.defaultName, !r.Direct && r.Server == "", pAccInk, appTarget{}))
	}
	rows = append(rows, choice(appDirectIcon(), "Direct", "Connect without a proxy", r.Direct, pGood, appTarget{direct: true}))
	return pad(12, 0, 16, 16, container.NewVBox(appHeading("ROUTING"), appCard(rows...), gap(14), appHeading("SUBSCRIPTION SERVERS")))
}

func (p *panel) showAppDomains(name string, domains []string) {
	var popup *widget.PopUp
	rows := container.NewVBox()
	for _, domain := range domains {
		if host, exact := strings.CutPrefix(domain, "full:"); exact {
			domain = "= " + host
		}
		rows.Add(pad(4, 4, 0, 0, fitText(domain, 245, 12, pText, false)))
	}
	list := container.NewGridWrap(fyne.NewSize(260, min(268, rows.MinSize().Height)), container.NewVScroll(rows))
	content := container.NewVBox(txt(name, 15, pText, true, false), gap(8), txt("Includes subdomains. = means exact host.", 11, pMute, false, false), gap(8), list, gap(12), button("Done", pAccInk, func() { popup.Hide() }))
	popup = widget.NewModalPopUp(pad(15, 15, 15, 15, content), p.win.Canvas())
	popup.Show()
}

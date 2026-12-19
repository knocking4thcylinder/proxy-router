//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

func (m appMatch) icon(size float32) fyne.CanvasObject {
	return panelGlyph("app-"+m.label, m.path, pAccInk, size)
}

func (p *panel) customApp() fyne.CanvasObject {
	d := p.appDraft
	tabs := container.NewGridWithColumns(4)
	for _, m := range []appMatch{processMatch, commandMatch, domainMatch, ipMatch} {
		active := m == d.kind
		ink, bg := pMute, pNone
		if active {
			ink, bg = pText, pSeg
		}
		line := txt(m.tab, 12, ink, active, false)
		tabs.Add(newTap(rounded(bg, pNone, 8, pad(9, 9, 0, 0, container.NewCenter(line))), func() {
			if active && !d.manual {
				return
			}
			*d = appRouteDraft{kind: m}
			p.show("customApp")
		}))
	}
	search := &desktopSearch{p: p}
	p.prepareSearch(&search.Entry, search)
	search.ExtendBaseWidget(search)
	p.desktopSearch = search
	search.SetPlaceHolder(d.kind.example)
	if d.manual {
		search.SetPlaceHolder("Process name or executable path")
	}
	search.SetText(d.value)
	search.CursorColumn = len([]rune(d.value))
	body := container.NewVBox(p.backHeader("Add route"), gap(9), rounded(pInset, pNone, 12, pad(4, 4, 4, 4, tabs)),
		gap(12), search, gap(14))
	if (d.kind == processMatch || d.kind == commandMatch) && !d.manual {
		body.Add(p.desktopPicker(search))
	} else {
		body.Add(p.addressPicker(search))
	}
	return pad(10, 14, 16, 16, body)
}

func (p *panel) chooseMatch(edit appRouteEdit) {
	routes, err := config.LoadAppRoutes(p.t.dir)
	if err != nil {
		notify("Couldn’t load app routes", err.Error())
		return
	}
	if r, ok := routes[edit.name]; ok {
		edit.route = r
	}
	p.pickAppServer(edit)
}

func (p *panel) addressPicker(search *desktopSearch) fyne.CanvasObject {
	d := p.appDraft
	content := container.NewVBox()
	var catalog config.AppCatalog
	if d.kind == domainMatch {
		catalog = loadCatalog(domainCachePath())
	}
	var matches []appRouteEdit
	refresh := func(q string) {
		d.value = q
		content.Objects = nil
		matches = nil
		var rows []fyne.CanvasObject
		add := func(edit appRouteEdit, icon fyne.CanvasObject, sub string) {
			matches = append(matches, edit)
			desc := container.NewVBox(fitText(edit.title(), 218, 13, pText, true), gap(2), fitText(sub, 218, 11, pMute, false))
			line := container.NewHBox(container.NewCenter(container.NewGridWrap(fyne.NewSize(25, 25), icon)), gap(10), desc, layout.NewSpacer(), panelChevron())
			rows = append(rows, newTap(pad(10, 10, 12, 12, line), func() { p.chooseMatch(edit) }))
		}
		edit, err := d.edit()
		if err == nil {
			sub := "Includes subdomains"
			if d.kind == ipMatch {
				sub = "Destination IP or subnet"
			} else if d.manual {
				sub = "Executable"
			}
			add(edit, rounded(pSeg, pNone, 7, container.NewCenter(d.kind.icon(16))), sub)
		}
		if d.kind == domainMatch {
			query := strings.ToLower(strings.TrimSpace(q))
			if err == nil {
				query = edit.route.Domain
			}
			names := config.AppPresets()
			names = slices.DeleteFunc(names, func(n string) bool { return slices.Contains(quickServices, n) })
			for _, name := range slices.Concat(quickServices, names) {
				domains := catalog.Domains(name)
				if !strings.Contains(strings.ToLower(name+" "+strings.Join(domains, " ")), query) &&
					!slices.ContainsFunc(domains, func(suffix string) bool { return strings.HasSuffix(query, "."+suffix) }) {
					continue
				}
				summary := domains[0]
				if len(domains) > 1 {
					summary += fmt.Sprintf("  +%d", len(domains)-1)
				}
				add(appRouteEdit{name: name}, serviceIcon(name), summary)
			}
		}
		if len(rows) > 0 {
			content.Add(appCard(rows...))
		} else {
			hint := err.Error()
			if strings.TrimSpace(q) == "" {
				hint = "Enter a destination IP or CIDR subnet."
				if d.manual {
					hint = "Enter the process that opens the connection."
				}
			} else if d.kind == domainMatch {
				hint = "No service found. Try a domain or URL."
			}
			content.Add(pad(10, 10, 5, 5, fitText(hint, 294, 12, pMute, false)))
		}
		content.Refresh()
	}
	scroll := container.NewVScroll(content)
	search.OnChanged = func(q string) { refresh(q); scroll.ScrollToTop() }
	search.OnSubmitted = func(string) {
		if len(matches) == 1 {
			p.chooseMatch(matches[0])
		}
	}
	refresh(search.Text)
	if d.kind == domainMatch {
		return container.NewVBox(appHeading(fmt.Sprintf("SERVICES   %d", len(config.AppPresets()))), container.NewGridWrap(fyne.NewSize(panelWidth-32, 328), scroll),
			gap(10), txt("Paste a URL to route its domain and subdomains.", 11, pMute, false, false))
	}
	var footer fyne.CanvasObject = txt("Supports IPv4 and IPv6.", 11, pMute, false, false)
	if d.manual {
		footer = button("Browse installed apps", pAccInk, func() { d.manual = false; d.value = ""; p.show("customApp") })
	}
	return container.NewVBox(appHeading(strings.ToUpper(d.kind.label)), container.NewGridWrap(fyne.NewSize(panelWidth-32, 85), scroll), gap(10), footer)
}

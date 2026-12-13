//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

const pickerRowHeight = 52

// Fyne sends key events exclusively to the focused widget.
type pickerSearch struct {
	widget.Entry
	picker *serverPicker
}

func (e *pickerSearch) TypedKey(k *fyne.KeyEvent) {
	switch k.Name {
	case fyne.KeyEscape:
		e.picker.p.typedKey(k)
	case fyne.KeyDown:
		if len(e.picker.rows) > 0 {
			e.picker.p.win.Canvas().Focus(e.picker.list)
			e.picker.list.Highlight(0)
		}
	default:
		e.Entry.TypedKey(k)
	}
}

type pickerList struct {
	widget.List
	picker      *serverPicker
	highlighted int
}

func (l *pickerList) Highlight(id widget.ListItemID) {
	if id >= 0 && id < l.Length() {
		l.highlighted = id
	}
	l.List.Highlight(id)
}

func (l *pickerList) TypedKey(k *fyne.KeyEvent) {
	switch k.Name {
	case fyne.KeyEscape:
		l.picker.p.typedKey(k)
	case fyne.KeyReturn, fyne.KeyEnter:
		l.List.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
	case fyne.KeyUp:
		if l.highlighted <= 0 {
			if l.picker.p.win != nil {
				l.picker.p.win.Canvas().Focus(l.picker.search)
			}
			return
		}
		l.highlighted--
		l.List.TypedKey(k)
	case fyne.KeyDown:
		if l.highlighted < l.Length()-1 {
			l.highlighted++
		}
		l.List.TypedKey(k)
	default:
		l.List.TypedKey(k)
	}
}

// Keep the entry and virtual list alive across scan updates. Only visible
// rows need Fyne objects, even when searching several large subscriptions.
type serverPicker struct {
	p                              *panel
	model                          trayModel
	defaultName                    string
	filter                         pickerFilter
	ranks                          map[serverID]int
	matches                        []trayServer
	rows                           []pickerRow
	root, header, controls, footer *fyne.Container
	tabScroll                      *container.Scroll
	search                         *pickerSearch
	list                           *pickerList
}

// Keep the icons inside the entry so the focus ring encloses the whole field.
func (p *panel) prepareSearch(entry *widget.Entry, target fyne.Focusable) {
	entry.Icon = theme.SearchIcon()
	entry.ActionItem = newTap(pad(8, 8, 8, 8, container.NewCenter(imageOf(theme.CancelIcon(), 16))), func() {
		entry.SetText("")
		if p.win != nil {
			p.win.Canvas().Focus(target)
		}
	})
}

func (p *panel) newPicker(m trayModel) *serverPicker {
	v := &serverPicker{p: p, header: container.NewStack(), controls: container.NewStack(), footer: container.NewStack()}
	v.search = &pickerSearch{picker: v}
	p.prepareSearch(&v.search.Entry, v.search)
	v.search.ExtendBaseWidget(v.search)
	v.search.SetPlaceHolder("Search name, country or subscription")
	v.search.OnChanged = func(q string) { v.filter.query = q; v.reset() }
	v.search.OnSubmitted = func(string) {
		if len(v.matches) == 1 {
			v.choose(v.matches[0])
		}
	}
	v.list = &pickerList{picker: v}
	v.list.Length = func() int { return max(1, len(v.rows)) }
	v.list.CreateItem = func() fyne.CanvasObject {
		return container.NewStack(container.NewGridWrap(fyne.NewSize(1, pickerRowHeight), gap(1)))
	}
	v.list.UpdateItem = func(i int, o fyne.CanvasObject) {
		cell := o.(*fyne.Container)
		if i >= len(v.rows) {
			empty := "No matching servers"
			if v.filter.query == "" {
				switch v.filter.scope {
				case "Saved":
					empty = "Star a server to save it here"
				case "Recent":
					empty = "No recent servers yet"
				}
			}
			cell.Objects = []fyne.CanvasObject{container.NewCenter(txt(empty, 13, pMute, false, false))}
		} else {
			cell.Objects = []fyne.CanvasObject{v.row(v.rows[i])}
		}
		cell.Refresh()
	}
	v.list.ExtendBaseWidget(v.list)
	v.list.HideSeparators = true
	v.list.OnSelected = func(i int) {
		v.list.highlighted = i
		v.list.UnselectAll()
		if i < len(v.rows) {
			v.activate(v.rows[i])
		}
	}
	height := float32(6 * pickerRowHeight)
	if p.appEdit != nil {
		v.filter.flat = true
		v.defaultName = appDefault(p.t.dir, m.selName)
		height = 5 * pickerRowHeight
		if p.appDraft != nil && !p.appEdit.route.Direct && p.appEdit.route.Server == "" {
			height += pickerRowHeight
		}
	}
	top := container.NewVBox(v.header)
	if p.appEdit != nil {
		top.Add(v.controls)
		top.Add(pad(0, 5, 16, 16, v.search))
	} else {
		top.Add(pad(2, 2, 13, 13, v.search))
		top.Add(v.controls)
	}
	v.root = container.NewVBox(top,
		container.NewGridWrap(fyne.NewSize(panelWidth, height), pad(0, 0, 8, 8, v.list)), v.footer)
	v.update(m)
	return v
}

func (v *serverPicker) reset() {
	v.ranks = nil
	v.p.order = nil
	v.update(v.model)
	v.list.ScrollToOffset(0)
	v.list.Highlight(0)
}

func (v *serverPicker) update(m trayModel) {
	if edit := v.p.appEdit; edit != nil {
		m.selGroup, m.selName = edit.route.Group, edit.route.Server
		m.auto, m.autoSet = false, false
	}
	v.model = m
	p := v.p
	if !slices.ContainsFunc(m.groups, func(g trayGroup) bool { return g.name == v.filter.group }) {
		v.filter.group = ""
	}
	p.mu.Lock()
	testing := p.testDone != nil
	var at time.Time
	if p.fullScan != nil {
		at = p.fullScan.finished
	}
	note := scanNote(testing, p.done, p.total, p.speedDone, p.speedTotal, at)
	results := maps.Clone(p.results)
	p.mu.Unlock()
	v.catalog(testing, results)
	if m.actionErr != "" {
		note = "Action failed · Log"
	}
	head := container.NewHBox(p.backHeader("Servers"), gap(5), txt(fmt.Sprint(len(v.matches)), 12, pMute, false, false), layout.NewSpacer(), newTap(pad(9, 9, 0, 9, fitText(note, 161, 10.5, pAccInk, false)), func() {
		if m.actionErr != "" {
			openText(filepath.Join(p.t.dir, "panel.log"))
		} else {
			go p.ping()
		}
	}))
	if edit := p.appEdit; edit != nil {
		title := edit.title()
		if edit.route.Process != "" {
			title = p.processLabel(edit.route.Process)
		}
		head = container.NewHBox(p.backHeader(title))
		if len(config.AppDomains(edit.name)) > 0 {
			head.Add(layout.NewSpacer())
			head.Add(button("Domains", pAccInk, func() { p.showAppDomains(edit.name, loadCatalog(domainCachePath()).Domains(edit.name)) }))
			head.Add(gap(14))
		}
	}
	v.header.Objects = []fyne.CanvasObject{pad(6, 5, 4, 0, head)}
	v.controls.Objects = []fyne.CanvasObject{v.filters()}
	v.footer.Objects = []fyne.CanvasObject{v.bottom()}
	v.root.Refresh()
}

func pickerTab(label string, active bool, width float32, fn func()) fyne.CanvasObject {
	fg, bg := pMute, pNone
	if active {
		fg, bg = pAccInk, pSeg
	}
	return newTap(rounded(bg, pNone, 8, pad(8, 8, 1, 1, container.NewCenter(fitText(label, width, 12, fg, active)))), fn)
}

func (v *serverPicker) filters() fyne.CanvasObject {
	if v.p.appEdit != nil {
		return v.appChoices()
	}
	f := &v.filter
	groups := v.model.groups
	count := 0
	for _, g := range groups {
		count += len(g.servers)
	}
	tabs := container.NewGridWithColumns(len(groups) + 1)
	add := func(name, label string, n int) {
		width := float32(300 / min(3, len(groups)+1))
		tabs.Add(pickerTab(fmt.Sprintf("%s  %d", label, n), name == f.group, width, func() { f.group = name; v.reset() }))
	}
	add("", "All", count)
	for _, g := range groups {
		add(g.name, g.name, len(g.servers))
	}
	var strip fyne.CanvasObject = tabs
	if len(groups) > 2 {
		// Reuse the scroller so scan updates and filter changes preserve its offset.
		var cells []fyne.CanvasObject
		for _, o := range tabs.Objects {
			cells = append(cells, container.NewGridWrap(fyne.NewSize(105, 34), o))
		}
		if v.tabScroll == nil {
			v.tabScroll = container.NewHScroll(container.NewHBox(cells...))
		} else {
			line := v.tabScroll.Content.(*fyne.Container)
			line.Objects = cells
			line.Refresh()
		}
		strip = v.tabScroll
	} else {
		v.tabScroll = nil
	}
	view := "Countries"
	if f.flat || f.query != "" {
		view = "List"
	}
	sort := "Latency ↑"
	if f.byName {
		sort = "Name ↑"
	}
	tools := container.NewGridWithColumns(4, pickerTab(view, f.scope == "", 76, func() {
		if f.scope == "" && f.query == "" {
			f.flat = !f.flat
		}
		f.scope = ""
		if f.query != "" {
			v.search.SetText("")
		} else {
			v.reset()
		}
	}))
	for _, scope := range []string{"Saved", "Recent"} {
		tools.Add(pickerTab(scope, f.scope == scope, 72, func() {
			if f.scope == scope {
				f.scope = ""
			} else {
				f.scope = scope
			}
			v.reset()
		}))
	}
	if f.scope == "Recent" {
		tools.Add(container.NewCenter(txt("Latest", 11, pDim, false, false)))
	} else {
		tools.Add(pickerTab(sort, false, 76, func() { f.byName = !f.byName; v.reset() }))
	}
	return pad(8, 0, 13, 13, container.NewVBox(rounded(pInset, pNone, 11, pad(3, 3, 3, 3, strip)), gap(5), tools, gap(4), hline()))
}

func (v *serverPicker) bottom() fyne.CanvasObject {
	m := v.model
	if edit := v.p.appEdit; edit != nil {
		note := "Other routes stay unchanged."
		if v.p.appDraft != nil {
			note = "Select a route to save it."
		}
		if edit.route.Server != "" {
			note = edit.route.Group + " / " + edit.route.Server
		}
		return pad(12, 12, 16, 16, fitText(note, 300, 11, pMute, false))
	}
	label := "Fastest"
	if m.busy {
		label = "Working…"
	}
	var fastest fyne.CanvasObject
	if len(v.matches) > 0 {
		fastest = button(label, pAccInk, func() {
			allowed := make(map[string]bool, len(v.matches))
			for _, s := range v.matches {
				allowed[s.key()] = true
			}
			v.p.selectMatching(allowed, v.filter.group)
		})
	}
	var selected fyne.CanvasObject = txt("No server selected", 12, pMute, false, false)
	if m.selName != "" {
		flag, name := panelLabel(m.selName)
		sub := m.selGroup + " · Selected"
		if m.autoSet || m.auto {
			sub = m.selGroup + " · Auto-switch"
		}
		selected = newTap(container.NewHBox(imageBytes(flagIcon(flag), 21), gap(9), container.NewVBox(fitText(name, 175, 13, pText, true), fitText(sub, 175, 11, pMute, false))), v.locate)
	}
	strut := canvas.NewRectangle(pNone)
	strut.SetMinSize(fyne.NewSize(0, 32))
	return rounded(pCard, pNone, 0, pad(10, 10, 14, 14, container.NewStack(strut, container.NewBorder(nil, nil, selected, fastest))))
}

func (v *serverPicker) locate() {
	v.filter = pickerFilter{group: v.model.selGroup, flat: true}
	if v.search.Text != "" {
		v.search.SetText("")
	} else {
		v.reset()
	}
	for i, s := range v.matches {
		if s.name == v.model.selName {
			v.list.ScrollTo(i)
			return
		}
	}
}

func (v *serverPicker) row(r pickerRow) fyne.CanvasObject {
	if c := r.country; c != nil {
		summary := fmt.Sprintf("%d servers", len(c.servers))
		if len(c.servers) == 1 {
			summary = "1 server"
		}
		if c.selected {
			summary += " · Selected"
		}
		speed := "…"
		if c.working > 0 {
			speed = fmt.Sprintf("from %d ms", c.best.Latency.Milliseconds())
		} else if c.tested == len(c.servers) {
			speed = "Offline"
		}
		arrow := theme.NavigateNextIcon()
		if countryKey(c.trayCountry) == v.filter.expanded {
			arrow = theme.MenuDropDownIcon()
		}
		row := container.NewHBox(imageBytes(flagIcon(c.flag), 22), gap(10), container.NewVBox(fitText(c.name, 147, 13.5, pText, true), txt(summary, 11, pMute, false, false)), layout.NewSpacer(), txt(speed, 11, pMute, false, true), gap(9), imageOf(arrow, 16))
		return newTap(pad(8, 8, 9, 13, row), func() { v.activate(r) })
	}
	s := r.server
	flag, _ := splitFlag(s.name)
	bg, fg, sub := pNone, pText, s.group
	if v.model.selGroup == s.group && v.model.selName == s.name {
		bg, fg, sub = pAccSoft, pAccInk, sub+" · Selected"
	}
	saved := slices.Contains(v.p.prefs.Saved, s.id())
	star := "icons/save.png"
	if saved {
		star = "icons/saved.png"
	}
	toggle := newTap(pad(14, 14, 10, 12, iconImage(star, 18)), func() {
		prefs := &v.p.prefs
		if i := slices.Index(prefs.Saved, s.id()); i >= 0 {
			prefs.Saved = slices.Delete(prefs.Saved, i, i+1)
		} else {
			prefs.Saved = append(prefs.Saved, s.id())
		}
		v.p.savePrefs()
		v.update(v.model)
	})
	speed := v.p.latency(s.group, s.name, 11)
	width := max(95, 222-speed.MinSize().Width)
	text := container.NewVBox(fitText(s.label, width, 13, fg, true), gap(2), fitText(sub, width, 11, pMute, false))
	content := container.NewHBox(imageBytes(flagIcon(flag), 20), gap(10), text, layout.NewSpacer(), container.NewCenter(speed))
	choose := newTap(pad(8, 8, 10, 4, content), func() { v.choose(s) })
	return rounded(bg, pNone, 10, container.NewBorder(nil, nil, nil, toggle, choose))
}

func (v *serverPicker) activate(r pickerRow) {
	if r.country == nil {
		v.choose(r.server)
		return
	}
	key := countryKey(r.country.trayCountry)
	if v.filter.expanded == key {
		v.filter.expanded = ""
		v.update(v.model)
		return
	}
	v.filter.expanded = key
	v.update(v.model)
	for i, row := range v.rows {
		if row.country != nil && countryKey(row.country.trayCountry) == key {
			// Collapsing the previous country can move this header up.
			// Keep keyboard activation on the header at its new index.
			v.list.Highlight(i)
			v.list.ScrollToOffset(float32(i * pickerRowHeight))
			break
		}
	}
}

func (v *serverPicker) choose(s trayServer) {
	if v.p.appEdit != nil {
		v.p.chooseAppTarget(appTarget{serverID: s.id()})
		return
	}
	if v.p.t.selectServer(s.group, s.name) {
		v.p.prefs.remember(s.id())
		v.p.savePrefs()
		v.p.show("home")
	}
}

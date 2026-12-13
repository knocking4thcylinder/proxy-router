//go:build cgo && (linux || darwin)

package cli

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

type desktopApp struct {
	Name    string
	Process string
}

// Persist only the matcher. Reconstruct the display name for saved
// bundle routes even when the app is no longer installed.
func (p *panel) processLabel(process string) string {
	for _, app := range p.desktopApps {
		if app.Process == process {
			return app.Name
		}
	}
	base := filepath.Base(process)
	if strings.EqualFold(filepath.Ext(base), ".app") {
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
	if isCommandMatcher(process) {
		return commandLabel(process)
	}
	return process
}

func (p *panel) desktopAppRow(app desktopApp, kind appMatch) fyne.CanvasObject {
	var glyph fyne.CanvasObject = rounded(pSeg, pNone, 7, container.NewCenter(kind.icon(17)))
	if kind == processMatch {
		glyph = p.processIcon(app.Process, glyph)
	}
	icon := container.NewGridWrap(fyne.NewSize(27, 27), glyph)
	detail := strings.TrimSuffix(app.Process, "/")
	if antigravityVersions(app.Process) {
		detail = "All versions in the T3 install folder"
	}
	desc := container.NewVBox(fitText(app.Name, 214, 13, pText, true), gap(2), fitText(detail, 214, 11, pMute, false))
	return pad(8, 8, 11, 11, container.NewHBox(container.NewCenter(icon), gap(11), container.NewCenter(desc), layout.NewSpacer(), panelChevron()))
}

type desktopSearch struct {
	widget.Entry
	p *panel
}

func (s *desktopSearch) TypedKey(k *fyne.KeyEvent) {
	if k.Name == fyne.KeyEscape {
		if s.Text != "" {
			s.SetText("")
		} else {
			s.p.back()
		}
		return
	}
	s.Entry.TypedKey(k)
}

func (p *panel) desktopPicker(search *desktopSearch) fyne.CanvasObject {
	kind := p.appDraft.kind
	apps, discover := &p.desktopApps, listDesktopApps
	heading, noun := "INSTALLED APPS", "apps"
	if kind == commandMatch {
		apps, discover = &p.commands, listCommands
		heading, noun = "CLI EXECUTABLES", "commands"
	}
	var matches []desktopApp
	selectApp := func(app desktopApp) {
		edit, err := (appRouteDraft{kind: kind, value: app.Process}).edit()
		if err == nil {
			p.chooseMatch(edit)
		}
	}
	list := widget.NewList(func() int { return len(matches) }, func() fyne.CanvasObject {
		return container.NewStack(container.NewGridWrap(fyne.NewSize(1, 54), gap(1)))
	}, func(i int, obj fyne.CanvasObject) {
		cell := obj.(*fyne.Container)
		cell.Objects = []fyne.CanvasObject{p.desktopAppRow(matches[i], kind)}
		cell.Refresh()
	})
	list.HideSeparators = true
	list.OnSelected = func(i int) {
		list.UnselectAll()
		if i >= 0 && i < len(matches) {
			selectApp(matches[i])
		}
	}
	empty := txt("Finding installed "+noun+"…", 12, pMute, false, false)
	refresh := func(q string) {
		matches = nil
		normalize := func(s string) string {
			s = strings.ToLower(s)
			if kind == commandMatch {
				s = strings.ReplaceAll(s, "-", " ")
			}
			return s
		}
		terms := strings.Fields(normalize(q))
		for _, app := range *apps {
			text := normalize(app.Name + " " + app.Process)
			if !slices.ContainsFunc(terms, func(t string) bool { return !strings.Contains(text, t) }) {
				matches = append(matches, app)
			}
		}
		if len(matches) == 0 {
			empty.Text = "No matching " + noun
			if *apps == nil {
				empty.Text = "Finding installed " + noun + "…"
			} else if len(*apps) == 0 {
				empty.Text = "No installed " + noun + " found"
			}
			empty.Show()
			empty.Refresh()
		} else {
			empty.Hide()
		}
		list.Refresh()
		list.ScrollToTop()
	}
	search.OnChanged = func(q string) { p.appDraft.value = q; refresh(q) }
	search.OnSubmitted = func(string) {
		if len(matches) == 1 {
			selectApp(matches[0])
		}
	}
	manual := button("Enter a process name or path", pAccInk, func() {
		p.appDraft.kind = processMatch
		p.appDraft.manual = true
		p.appDraft.value = ""
		p.show("customApp")
	})
	refresh(search.Text)
	if *apps == nil {
		go func() {
			found := slices.Clone(discover())
			slices.SortFunc(found, func(a, b desktopApp) int {
				return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Process, b.Process))
			})
			seen := make(map[string]bool)
			found = slices.DeleteFunc(found, func(a desktopApp) bool {
				duplicate := seen[a.Process]
				seen[a.Process] = true
				return duplicate
			})
			fyne.Do(func() {
				if p.desktopSearch != search {
					return
				}
				*apps = append([]desktopApp{}, found...)
				refresh(search.Text)
			})
		}()
	}
	return container.NewVBox(appHeading(heading),
		rounded(pCard, pNone, 12, container.NewGridWrap(fyne.NewSize(panelWidth-32, 324), container.NewStack(list, container.NewCenter(empty)))),
		gap(12), manual)
}

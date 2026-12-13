//go:build cgo && (linux || darwin)

package cli

import (
	"maps"
	"os/user"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestPanelAppRoutes(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	target := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	p := &panel{t: &tray{dir: t.TempDir(), userT: target, sysT: target}, win: w}
	state, err := config.LoadState(p.t.dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}, {Name: "Seattle"}, {Name: "Amsterdam"}}
	state.SelectAuto(state.Entries()[0], "manual")
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	p.show("apps")
	w.Show()
	for _, obj := range []fyne.CanvasObject{p.appRoutes(true, runStatus{}), p.appRoutes(false, runStatus{})} {
		if obj.MinSize().Width > panelWidth {
			t.Errorf("panel overflow: %v", obj.MinSize())
		}
	}
	for name, server := range map[string]string{"Gemini": "Seattle", "YouTube": "Amsterdam"} {
		p.pickAppServer(appRouteEdit{name: name})
		if p.picker.model.selName != "" {
			t.Fatal("global selection highlighted for a new app")
		}
		p.picker.search.SetText(server)
		p.picker.search.OnSubmitted(server)
		if p.page != "apps" {
			t.Fatalf("after choosing %s: %s", server, p.page)
		}
	}
	routes, err := config.LoadAppRoutes(p.t.dir)
	if err != nil || routes["Gemini"].Server != "Seattle" || routes["YouTube"].Server != "Amsterdam" {
		t.Fatalf("routes: %v %v", routes, err)
	}
	live := runStatus{Mode: "tun", State: "running", Service: true, AppRevision: routes.Revision()}
	if view := test.RenderObjectToMarkup(p.appRoutes(true, live)); !strings.Contains(view, "Routes loaded") {
		t.Error("missing reload confirmation")
	}
	live.AppRevision = "previous"
	if view := test.RenderObjectToMarkup(p.appRoutes(true, live)); !strings.Contains(view, "Waiting for reload") {
		t.Error("old configuration shown as applied")
	}
	state, err = config.LoadState(p.t.dir)
	if err != nil || state.Selected.Name != "Paris" || !state.Selected.Auto {
		t.Fatalf("changed default: %v, %v", state.Selected, err)
	}
	p.pickAppServer(appRouteEdit{"Gemini", routes["Gemini"]})
	if p.picker.model.selName != "Seattle" || p.picker.model.autoSet {
		t.Error("wrong route highlighted")
	}
	markup := test.RenderObjectToMarkup(p.picker.root)
	if !strings.Contains(markup, "Follow default") || strings.Contains(markup, "Fastest") {
		t.Fatalf("app picker: %s", markup)
	}
	p.chooseAppTarget(appTarget{})
	routes, err = config.LoadAppRoutes(p.t.dir)
	if err != nil || len(routes) != 1 || routes["YouTube"].Server != "Amsterdam" {
		t.Fatalf("remove: %v, %v", routes, err)
	}
	p.pickAppServer(appRouteEdit{name: "process:test", route: config.AppRoute{Process: "test"}})
	p.back()
	if p.page != "apps" || p.appEdit != nil {
		t.Fatal("back retained app choice")
	}
	p.show("servers")
	if p.picker.model.selName != "Paris" {
		t.Fatal("normal server picker lost its selection")
	}
}

func TestAppRoutingChoices(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	scope := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	p := &panel{t: &tray{dir: t.TempDir(), userT: scope, sysT: scope}, win: w, desktopApps: []desktopApp{}}
	state, _ := config.LoadState(p.t.dir)
	state.Manual = []*share.Server{{Name: "Paris"}, {Name: "Direct"}}
	state.SelectAuto(state.Entries()[0], "manual")
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	load := func() config.AppRoutes {
		a, err := config.LoadAppRoutes(p.t.dir)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	p.show("apps")
	w.Show()
	tap := func(x, y float32) { test.TapCanvas(w.Canvas(), fyne.NewPos(x, y)) }
	p.pickAppServer(appRouteEdit{name: "Telegram"})
	v := p.picker
	pos := a.Driver().AbsolutePositionForObject
	if pos(v.search).Y < pos(v.controls).Y+v.controls.Size().Height || pos(v.search).Y+v.search.Size().Height > pos(v.list).Y {
		t.Fatal("search must sit between routing choices and subscription rows")
	}
	if w.Canvas().Focused() != v.search || v.search.Theme().Size(theme.SizeNameInputBorder) < 1 {
		t.Fatal("missing search focus or visible caret")
	}
	test.Type(v.search, "Paris")
	test.TapCanvas(w.Canvas(), pos(v.search).Add(fyne.NewPos(v.search.Size().Width-15, 15)))
	if v.search.Text != "" || w.Canvas().Focused() != v.search {
		t.Fatal("clear did not restore search focus")
	}
	tap(100, 160)
	if got := load()["Telegram"]; !got.Direct || got.Server != "" {
		t.Fatalf("Direct: %+v", got)
	}
	p.pickAppServer(appRouteEdit{"Telegram", load()["Telegram"]})
	p.picker.search.SetText("Direct")
	p.picker.search.OnSubmitted("Direct")
	if got := load()["Telegram"]; got.Direct || got.Server != "Direct" {
		t.Fatalf("named server: %+v", got)
	}
	p.pickAppServer(appRouteEdit{"Telegram", load()["Telegram"]})
	tap(100, 108)
	if len(load()) != 0 {
		t.Fatal("Follow default retained an override")
	}
	tap(300, 30)
	if p.page != "customApp" {
		t.Fatal(p.page)
	}
	tap(280, 80)
	if p.appDraft.kind != ipMatch {
		t.Fatal("did not select IP")
	}
	test.Type(p.desktopSearch, "203.0.113.0/24")
	tap(100, 205)
	if p.page != "appServer" {
		t.Fatal(p.page)
	}
	p.back()
	if p.page != "customApp" || p.appDraft.value != "203.0.113.0/24" {
		t.Fatal("back lost draft")
	}
	tap(100, 205)
	tap(100, 108)
	if got := load()["ip:203.0.113.0/24"]; !got.Direct || got.IP != "203.0.113.0/24" {
		t.Fatalf("custom direct: %+v", got)
	}
	if p.appDraft != nil || p.page != "apps" {
		t.Fatal("draft still open")
	}
	state, err := config.LoadState(p.t.dir)
	if err != nil || state.Selected.Name != "Paris" || !state.Selected.Auto {
		t.Fatal("global selection changed")
	}
}

func TestAppDraftValidation(t *testing.T) {
	for _, tc := range []struct {
		kind        appMatch
		value, name string
	}{
		{domainMatch, " Example.COM. ", "domain:example.com"},
		{ipMatch, "2001:DB8::1/128", "ip:2001:db8::1"},
		{processMatch, " /usr/bin/test ", "process:/usr/bin/test"},
		{domainMatch, "example.com:443", ""},
		{ipMatch, "203.0.113.8/24", ""},
		{processMatch, " ", ""},
	} {
		edit, err := (appRouteDraft{kind: tc.kind, value: tc.value}).edit()
		if (err == nil) != (tc.name != "") || edit.name != tc.name {
			t.Errorf("%+v => %v %v", tc, edit, err)
		}
	}
}

func TestInstalledAppPicker(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	scope := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	const bundle = "/Applications/Example Browser.app/"
	p := &panel{t: &tray{dir: t.TempDir(), userT: scope, sysT: scope}, win: w,
		desktopApps: []desktopApp{{"Calendar", "calendar"}, {"Example Browser", bundle}},
		appIcons:    map[string]fyne.Resource{"calendar": nil, bundle: nil}}
	p.show("customApp")
	w.Show()
	tap := func(x, y float32) { test.TapCanvas(w.Canvas(), fyne.NewPos(x, y)) }
	if p.page != "customApp" || p.desktopSearch == nil || w.Canvas().Focused() != p.desktopSearch {
		t.Fatalf("picker not focused: %s", p.page)
	}
	if w.Content().MinSize().Width > panelWidth {
		t.Fatal(w.Content().MinSize())
	}
	test.Type(p.desktopSearch, "nothing")
	if !strings.Contains(test.RenderObjectToMarkup(w.Content()), "No matching apps") {
		t.Fatal("missing empty state")
	}
	p.desktopSearch.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	test.Type(p.desktopSearch, "browser EXAMPLE")
	p.refresh()
	if p.desktopSearch.Text != "browser EXAMPLE" {
		t.Fatal("refresh reset search")
	}
	tap(110, 205)
	if p.page != "appServer" || p.appEdit.route.Process != bundle {
		t.Fatalf("picker selection: %s %#v", p.page, p.appEdit)
	}
	p.back()
	if p.desktopSearch.Text != "browser EXAMPLE" {
		t.Fatal("back lost search")
	}
	tap(110, 205)
	tap(100, 108)
	routes, err := config.LoadAppRoutes(p.t.dir)
	if r := routes["process:"+bundle]; err != nil || !r.Direct || r.Process != bundle || p.page != "apps" {
		t.Fatalf("route save: %s %v %v", p.page, routes, err)
	}
	if !strings.Contains(test.RenderObjectToMarkup(w.Content()), "Example Browser") {
		t.Fatal("missing app label")
	}
	p.show("customApp")
	tap(110, 530)
	if p.page != "customApp" || !p.appDraft.manual {
		t.Fatal("manual entry unreachable")
	}
}

func TestServicePicker(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	scope := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	p := &panel{t: &tray{dir: t.TempDir(), userT: scope, sysT: scope}, win: w, desktopApps: []desktopApp{}}
	p.show("customApp")
	w.Show()
	tap := func(x, y float32) { test.TapCanvas(w.Canvas(), fyne.NewPos(x, y)) }
	tap(210, 80)
	if p.appDraft.kind != domainMatch {
		t.Fatal("Services tab")
	}
	test.Type(p.desktopSearch, "spotify")
	tap(80, 215)
	if p.page != "appServer" || p.appEdit.name != "Spotify" {
		t.Fatalf("service: %s %v", p.page, p.appEdit)
	}
	tap(100, 108)
	p.show("customApp")
	tap(210, 80)
	p.desktopSearch.SetText("https://Docs.Example.com/file?q=sample#part")
	tap(85, 215)
	if p.page != "appServer" || p.appEdit.route.Domain != "docs.example.com" {
		t.Fatal(p.page, p.appEdit)
	}
	tap(100, 108)
	routes, err := config.LoadAppRoutes(p.t.dir)
	if err != nil || len(routes) != 2 || !routes["Spotify"].Direct || !routes["domain:docs.example.com"].Direct {
		t.Fatal(routes, err)
	}
}

func TestDeleteAppRule(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	scope := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	dir := t.TempDir()
	p := &panel{t: &tray{dir: dir, userT: scope, sysT: scope}, win: w}
	state, err := config.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}}
	state.SelectAuto(state.Entries()[0], "manual")
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	routes := config.AppRoutes{"Gemini": {Group: "manual", Server: "missing"}, "YouTube": {Direct: true}}
	if err := routes.Save(dir); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		got, err := config.LoadAppRoutes(dir)
		if err != nil || !maps.Equal(got, routes) {
			t.Fatalf("got %v, want %v (%v)", got, routes, err)
		}
	}
	p.show("apps")
	w.Show()
	tap := func(x, y float32) { test.TapCanvas(w.Canvas(), fyne.NewPos(x, y)) }
	tap(304, 108)
	popup := w.Canvas().Overlays().Top()
	if popup == nil || !strings.Contains(test.RenderObjectToMarkup(popup), "Gemini") {
		t.Fatal("missing confirmation for blocked route")
	}
	check()
	tap(118, 326)
	if w.Canvas().Overlays().Top() != nil {
		t.Fatal("cancel left dialog open")
	}
	check()
	tap(304, 108)
	tap(223, 326)
	delete(routes, "Gemini")
	check()
	if p.page != "apps" || !strings.Contains(test.RenderObjectToMarkup(w.Content()), "ASSIGNED   1") {
		t.Fatal("assigned list did not refresh")
	}
	tap(304, 108)
	tap(223, 326)
	delete(routes, "YouTube")
	check()
	if strings.Contains(test.RenderObjectToMarkup(w.Content()), "ASSIGNED") {
		t.Fatal("empty assigned section retained")
	}
	tap(304, 108)
	if p.page != "appServer" || w.Canvas().Overlays().Top() != nil {
		t.Fatal("unassigned preset should open the picker")
	}
	got, err := config.LoadState(dir)
	if err != nil || got.Selected.Name != "Paris" || !got.Selected.Auto {
		t.Fatal("changed global selection")
	}
}

func TestDeleteCustomRule(t *testing.T) {
	dir := t.TempDir()
	for name, route := range (config.AppRoutes{
		"domain:example.org":              {Domain: "example.org", Direct: true},
		"ip:203.0.113.1":                  {IP: "203.0.113.1", Direct: true},
		"process:/bin/test":               {Process: "/bin/test", Direct: true},
		"process:/Applications/Test.app/": {Process: "/Applications/Test.app/", Direct: true},
	}) {
		routes := config.AppRoutes{name: route, "Gemini": {Direct: true}}
		if err := routes.Save(dir); err != nil {
			t.Fatal(err)
		}
		edit := appRouteEdit{name, route}
		changed := route
		changed.Direct, changed.Group, changed.Server = false, "manual", "new"
		routes[name] = changed
		if err := routes.Save(dir); err != nil {
			t.Fatal(err)
		}
		if err := edit.remove(dir); err == nil {
			t.Fatal("deleted stale selection")
		}
		got, err := config.LoadAppRoutes(dir)
		if err != nil || !maps.Equal(got, routes) {
			t.Fatal(got, err)
		}
		edit.route = changed
		if err := edit.remove(dir); err != nil {
			t.Fatal(err)
		}
		delete(routes, name)
		got, err = config.LoadAppRoutes(dir)
		if err != nil || !maps.Equal(got, routes) {
			t.Fatal(got, err)
		}
	}
}

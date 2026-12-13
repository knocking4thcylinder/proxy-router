//go:build cgo && (linux || darwin)

package cli

import (
	"os/user"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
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
	for _, obj := range []fyne.CanvasObject{p.appRoutes(true, runStatus{}), p.appRoutes(false, runStatus{}), p.customApp()} {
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
	p := &panel{t: &tray{dir: t.TempDir(), userT: scope, sysT: scope}, win: w}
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
	tap(100, 205)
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
	tap(100, 155)
	if len(load()) != 0 {
		t.Fatal("Follow default retained an override")
	}
	tap(300, 30)
	if p.page != "customApp" {
		t.Fatal(p.page)
	}
	tap(100, 222)
	if p.appDraft.kind != ipMatch {
		t.Fatal("did not select IP")
	}
	p.appDraft.value = "203.0.113.0/24"
	p.show("customApp")
	tap(100, 405)
	if p.page != "appServer" {
		t.Fatal(p.page)
	}
	p.back()
	if p.page != "customApp" || p.appDraft.value != "203.0.113.0/24" {
		t.Fatal("back lost draft")
	}
	tap(100, 405)
	tap(100, 155)
	if p.page != "customApp" || !p.appDraft.target.direct || len(load()) != 0 {
		t.Fatal("draft selection must wait for Add route")
	}
	tap(100, 460)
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
		edit, err := (appRouteDraft{kind: tc.kind, value: tc.value, target: appTarget{direct: true}}).edit()
		if (err == nil) != (tc.name != "") || edit.name != tc.name {
			t.Errorf("%+v => %v %v", tc, edit, err)
		}
	}
}

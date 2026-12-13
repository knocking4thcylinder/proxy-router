//go:build cgo && (linux || darwin)

package cli

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestAntigravityCommandPicker(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".t3/tools/antigravity-acp", runtime.GOOS+"-"+runtime.GOARCH, "versions/123456789")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "antigravity")
	if err := os.WriteFile(path, []byte("\xcf\xfa\xed\xfetest"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(home, "agy")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "script"), []byte("#!/usr/bin/env python"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "data"), []byte("\x7fELF"), 0600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(dir) + "/"
	next := filepath.Join(root, "new-version", "antigravity")
	if err := os.MkdirAll(filepath.Dir(next), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("\xcf\xfa\xed\xfetest"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{filepath.Join(home, "antigravity"), filepath.Join(dir, "helper"), filepath.Join(home, ".t3/tools/another/versions/123/antigravity"), filepath.Join(root, "antigravity")} {
		if commandMatcher(other) != other {
			t.Fatalf("unrelated command grouped: %s", other)
		}
	}
	commands := commandsIn(append(managedCommandDirs(home), home, "."))
	if len(commands) != 1 || commands[0].Process != root || commands[0].Name != "Antigravity CLI · T3" {
		t.Fatal(commands)
	}
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	scope := service.Target{Scope: service.User, User: &user.User{HomeDir: home}}
	p := &panel{t: &tray{dir: t.TempDir(), userT: scope, sysT: scope}, win: w, desktopApps: []desktopApp{}, commands: commands}
	state, _ := config.LoadState(p.t.dir)
	const server = "🌐Авто | Gemini"
	state.Manual = []*share.Server{{Name: "Default"}, {Name: server}}
	state.Select(state.Entries()[0])
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	p.show("customApp")
	w.Show()
	test.TapCanvas(w.Canvas(), fyne.NewPos(128, 80))
	if p.appDraft.kind != commandMatch || w.Content().MinSize().Width > panelWidth {
		t.Fatal(p.appDraft, w.Content().MinSize())
	}
	test.Type(p.desktopSearch, "antigravity-cli")
	test.TapCanvas(w.Canvas(), fyne.NewPos(106, 205))
	if p.page != "appServer" || p.appEdit.route.Process != root {
		t.Fatal(p.page, p.appEdit)
	}
	p.picker.search.SetText(server)
	p.picker.search.OnSubmitted(server)
	routes, err := config.LoadAppRoutes(p.t.dir)
	r := routes["process:"+root]
	if commandMatcher(next) != r.Process || p.processLabel(r.Process) != "Antigravity CLI · T3" || !isCommandMatcher(r.Process) {
		t.Fatal("updated command lost its CLI route", r)
	}
	if err != nil || r.Server != server || r.Process != root || r.Group != "manual" {
		t.Fatal(routes, err)
	}
}

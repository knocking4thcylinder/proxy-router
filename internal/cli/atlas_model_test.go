//go:build cgo && (darwin || linux)

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestAtlasDefaultRoutePreservesRoutingFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "routing.yaml"), []byte("# keep this note\ndefault: proxy # keep this comment\ndomain_strategy: AsIs\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := setAtlasDefault(dir, "direct"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "routing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "# keep this note") || !strings.Contains(got, "# keep this comment") || !strings.Contains(got, "default: direct") {
		t.Fatalf("routing file changed unexpectedly: %s", got)
	}
}

func TestAtlasChangesPreserveSelection(t *testing.T) {
	dir := t.TempDir()
	state, err := config.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}, {Name: "🌐Авто | Gemini"}, {Name: "Direct"}}
	state.SelectAuto(state.Entries()[0], config.ManualGroup)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	read := func() config.AppRoutes {
		t.Helper()
		routes, err := config.LoadAppRoutes(dir)
		if err != nil {
			t.Fatal(err)
		}
		return routes
	}
	save := func(q atlasRequest) {
		t.Helper()
		q.Revision = read().Revision()
		if err := q.changeRule(dir); err != nil {
			t.Fatal(err)
		}
	}
	q := atlasRequest{Action: "save", Kind: "Preset", Value: "Gemini", Group: config.ManualGroup, Name: "🌐Авто | Gemini"}
	save(q)
	first := read()
	if first["Gemini"].Server != q.Name {
		t.Fatal(first)
	}
	save(atlasRequest{Action: "save", Kind: "Services", Value: "https://example.org/page", Direct: true})
	save(atlasRequest{Action: "save", Kind: "IP", Value: "203.0.113.1", Group: q.Group, Name: "Direct"})
	if got := read(); !got["domain:example.org"].Direct || got["ip:203.0.113.1"].Direct || got["ip:203.0.113.1"].Server != "Direct" {
		t.Fatal(got)
	}
	stale := atlasRequest{Action: "delete", Key: "Gemini", Revision: first.Revision()}
	if stale.changeRule(dir) == nil {
		t.Fatal("stale delete succeeded")
	}
	q.Revision = read().Revision()
	if q.changeRule(dir) == nil {
		t.Fatal("new rule replaced an existing assignment")
	}
	q.Key = "Gemini"
	q.Name = "withdrawn"
	if q.changeRule(dir) == nil {
		t.Fatal("missing server accepted")
	}
	q.Name = ""
	if q.changeRule(dir) == nil {
		t.Fatal("empty target removed a rule")
	}
	q.Direct = true
	save(q)
	if !read()["Gemini"].Direct {
		t.Fatal("expected bypass")
	}
	save(stale)
	if got := read(); len(got) != 2 || got["Gemini"].Direct {
		t.Fatal(got)
	}
	state, err = config.LoadState(dir)
	if err != nil || state.Selected.Name != "Paris" || !state.Selected.Auto {
		t.Fatalf("global selection changed: %v %v", state.Selected, err)
	}
}

func TestAtlasBridge(t *testing.T) {
	p := &panel{t: &tray{dir: t.TempDir()}}
	var icons map[string][]byte
	if err := json.Unmarshal(p.atlasJSON([]byte(`{"Action":"resources"}`)), &icons); err != nil || len(icons["on"]) == 0 || len(icons["app-gemini"]) == 0 {
		t.Fatal("missing Atlas artwork", err)
	}
	for _, request := range []string{`{"Action":"validate","Kind":"IP","Value":"bogus"}`, `{"Action":"validate","Kind":"Preset","Value":"unknown"}`, `{"Action":"xyz"}`} {
		if !strings.Contains(string(p.atlasJSON([]byte(request))), `"Error"`) {
			t.Fatal(request)
		}
	}
	var rule atlasRule
	if err := json.Unmarshal(p.atlasJSON([]byte(`{"Action":"validate","Kind":"Services","Value":"https://EXAMPLE.org/test"}`)), &rule); err != nil || rule.Value != "example.org" {
		t.Fatal(rule, err)
	}
	missing := atlasItem(appRouteEdit{"YouTube", config.AppRoute{Group: "a", Server: "b"}}, nil)
	if !missing.Blocked {
		t.Fatal("missing server must display blocked")
	}
	data, err := json.Marshal(atlasServer{serverID: serverID{"Test", "Server"}})
	if err != nil || !strings.Contains(string(data), `"Group":"Test","Name":"Server"`) {
		t.Fatalf("Swift server identity: %s %v", data, err)
	}
}

func TestAtlasManagedCommand(t *testing.T) {
	root := "/Users/test/.t3/tools/antigravity-acp/" + runtime.GOOS + "-" + runtime.GOARCH + "/versions/"
	edit, err := (atlasRequest{Kind: "CLI", Value: root + "v1/antigravity"}).draft()
	if err != nil || edit.route.Process != root || atlasItem(edit, nil).Kind != "CLI" {
		t.Fatal(edit, err)
	}
}

func TestAtlasDefaultRouteReload(t *testing.T) {
	for _, raw := range []string{"default: proxy # keep this comment\ndomain_strategy: AsIs\n", "default: proxy\npools:\n  default:\n    servers: [Paris]\n", "{default: proxy, domain_strategy: AsIs}\n", "domain_strategy: AsIs\n"} {
		dir := t.TempDir()
		filename := filepath.Join(dir, "routing.yaml")
		if err := os.WriteFile(filename, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{"direct", "proxy"} {
			if err := setAtlasDefault(dir, value); err != nil {
				t.Fatal(err)
			}
			got, err := config.LoadRules(filename)
			if err != nil || got.Default != value {
				t.Fatalf("reload %q: %#v %v", raw, got, err)
			}
			if strings.Contains(raw, "pools:") && len(got.Pools["default"].Servers) != 1 {
				t.Fatal("lost pool")
			}
		}
	}
}

func TestAtlasUpdateChannel(t *testing.T) {
	dir := t.TempDir()
	other := "stable"
	if buildChannel() == "stable" {
		other = "nightly"
	}
	for _, configured := range []string{"auto", buildChannel(), other} {
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("auto_update:\n  channel: "+configured+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		check, err := panelChannel(dir)
		if err != nil || check != updateChannel(configured) {
			t.Fatalf("check %q: %q, %v", configured, check, err)
		}
		flag, err := panelUpdateChannel(dir)
		if err != nil || (configured == other && flag != other) || (configured != other && flag != "") {
			t.Fatalf("install %q: %q, %v", configured, flag, err)
		}
	}
}

func TestAtlasExperimentalSetting(t *testing.T) {
	dir := t.TempDir()
	state, err := config.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}}
	state.SelectAuto(state.Entries()[0], config.ManualGroup)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	// Existing auto-switch selection keeps experimental visible until toggled.
	got, err := populateAtlas(atlasState{Auto: true}, dir, pickerPrefs{}, nil)
	if err != nil || !got.Experimental {
		t.Fatalf("expected existing auto selection to show experimental: %+v %v", got, err)
	}
	// Turning experimental off persists the choice and turns auto-switch off.
	if _, err := (atlasRequest{Action: "experimental", Enabled: false}).applyAtlas(dir, &pickerPrefs{}, nil); err != nil {
		t.Fatal(err)
	}
	state, err = config.LoadState(dir)
	if err != nil || state.Selected.Auto {
		t.Fatalf("expected auto-switch disabled: %+v %v", state.Selected, err)
	}
	if _, err := (atlasRequest{Action: "auto", Enabled: true}).applyAtlas(dir, &pickerPrefs{}, nil); err == nil {
		t.Fatal("expected enabling auto-switch while experimental is off to fail")
	}
	// Turning experimental back on allows auto-switch again.
	if _, err := (atlasRequest{Action: "experimental", Enabled: true}).applyAtlas(dir, &pickerPrefs{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := (atlasRequest{Action: "auto", Enabled: true}).applyAtlas(dir, &pickerPrefs{}, nil); err != nil {
		t.Fatal(err)
	}
	state, err = config.LoadState(dir)
	if err != nil || !state.Selected.Auto {
		t.Fatalf("expected auto-switch enabled: %+v %v", state.Selected, err)
	}
}

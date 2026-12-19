//go:build windows || (cgo && (darwin || linux))

package cli

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestAtlasRuleEditor(t *testing.T) {
	dir := t.TempDir()
	state, err := config.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}, {Name: "Авто | Gemini"}}
	state.SelectAuto(state.Entries()[0], config.ManualGroup)
	if err = state.Save(); err != nil {
		t.Fatal(err)
	}
	initial := config.AppRoutes{
		"Gemini":  {Group: config.ManualGroup, Server: "Авто | Gemini"},
		"YouTube": {Direct: true},
		"GitHub":  {Direct: true},
	}
	if err = initial.Save(dir); err != nil {
		t.Fatal(err)
	}
	read := func() (config.AppRoutes, ruleLabels) {
		t.Helper()
		r, err := config.LoadAppRoutes(dir)
		if err != nil {
			t.Fatal(err)
		}
		l, err := loadRuleLabels(dir)
		if err != nil {
			t.Fatal(err)
		}
		return r, l
	}
	apply := func(q atlasRequest, ok bool) {
		t.Helper()
		before, labels := read()
		if q.Revision == "" {
			q.Revision = labels.revision(before)
		}
		err := q.changeRule(dir)
		if (err == nil) != ok {
			t.Fatalf("request %+v, error %v", q, err)
		}
		if !ok {
			after, now := read()
			if !maps.Equal(before, after) || !maps.Equal(labels, now) {
				t.Fatal("failed edit changed data")
			}
		}
	}
	file := filepath.Join(dir, config.AppRoutesFile)
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	gem := atlasRequest{Action: "save", Key: "Gemini", Group: config.ManualGroup, Name: "Авто | Gemini", RuleLabel: RuleLabel{Alias: " Assistant ", Section: " Work "}}
	apply(gem, true)
	stale := gem
	stale.Revision = initial.Revision()
	apply(stale, false)
	apply(atlasRequest{Action: "save", Key: "GitHub", Direct: true, RuleLabel: RuleLabel{Section: "Work"}}, true)
	apply(atlasRequest{Action: "section", PreviousSection: "Work", Section: "Работа"}, true)
	routes, labels := read()
	if labels["Gemini"].Alias != "Assistant" || labels["Gemini"].Section != "Работа" || labels["GitHub"].Section != "Работа" || !maps.Equal(routes, initial) {
		t.Fatal(routes, labels)
	}
	after, err := os.Stat(file)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("presentation change rewrote daemon routes")
	}
	fi, err := os.Stat(filepath.Join(dir, labelsFile))
	if err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0600) {
		t.Fatal("incorrect label file permissions")
	}
	batch := atlasRequest{Action: "sectionTarget", PreviousSection: "Работа", Group: config.ManualGroup, Name: "missing"}
	apply(batch, false)
	batch.Name = "Paris"
	apply(batch, true)
	routes, _ = read()
	if routes["Gemini"].Server != "Paris" || routes["GitHub"].Server != "Paris" || !routes["YouTube"].Direct {
		t.Fatal(routes)
	}
	batch.Direct = true
	apply(batch, true)
	routes, _ = read()
	if !routes["Gemini"].Direct || !routes["GitHub"].Direct || routes["GitHub"].Group != "" {
		t.Fatal(routes)
	}

	replace := atlasRequest{Action: "save", Key: "GitHub", Kind: "Preset", Value: "YouTube", Direct: true, RuleLabel: RuleLabel{Alias: "Code", Section: "Работа"}}
	apply(replace, false)
	replace.Kind = "IP"
	replace.Value = "bad"
	apply(replace, false)
	replace.Kind = "Services"
	replace.Value = "https://example.org/page"
	apply(replace, true)
	routes, labels = read()
	key := "domain:example.org"
	if routes[key].Domain != "example.org" || !routes[key].Direct || labels[key].Alias != "Code" || len(routes) != 3 || len(labels) != 2 {
		t.Fatal(routes, labels)
	}
	if _, ok := labels["GitHub"]; ok {
		t.Fatal("old group member remained")
	}
	apply(atlasRequest{Action: "save", Key: "YouTube", Direct: true, RuleLabel: RuleLabel{Section: "Video"}}, true)
	apply(atlasRequest{Action: "section", PreviousSection: "Работа", Section: "Video"}, false)
	apply(atlasRequest{Action: "section", PreviousSection: "Работа"}, true)
	_, labels = read()
	if labels[key].Section != "" || labels[key].Alias != "Code" || labels["YouTube"].Section != "Video" {
		t.Fatal(labels)
	}
	apply(atlasRequest{Action: "delete", Key: key}, true)
	routes, labels = read()
	if _, ok := labels[key]; ok || len(routes) != 2 {
		t.Fatal(routes, labels)
	}
	for _, invalid := range []string{"a\nb", strings.Repeat("x", 81)} {
		apply(atlasRequest{Action: "save", Key: "Gemini", Direct: true, RuleLabel: RuleLabel{Alias: invalid}}, false)
	}
}

func TestAtlasCorruptLabels(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, labelsFile), []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	q := atlasRequest{Action: "save", Kind: "Preset", Value: "Gemini", Direct: true, Revision: config.AppRoutes{}.Revision()}
	if err := q.changeRule(dir); err == nil {
		t.Fatal("accepted corrupt labels")
	}
	if _, err := os.Stat(filepath.Join(dir, config.AppRoutesFile)); !os.IsNotExist(err) {
		t.Fatal("unexpected route write")
	}
}

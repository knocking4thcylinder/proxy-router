//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestPickerCatalog(t *testing.T) {
	m := trayModel{groups: []trayGroup{
		{name: "One", servers: []string{"🇩🇪 Frankfurt 01", "🌐 Авто | Gemini", "🇳🇱 Amsterdam 01"}},
		{name: "Two", servers: []string{"🇳🇱 Amsterdam 01", "🌐 Авто | Gemini"}},
	}}
	v := &serverPicker{p: &panel{}, model: m}
	results := map[string]engine.PingResult{
		pingKey("Two", "🇳🇱 Amsterdam 01"): {Latency: time.Millisecond},
		pingKey("One", "🇩🇪 Frankfurt 01"): {Latency: time.Second},
	}
	v.catalog(false, results)
	if len(v.rows) != 3 || v.rows[0].country.name != "No country" || v.rows[1].country.name != "Netherlands" {
		t.Fatalf("incorrect country groups: %+v", v.rows)
	}
	v.filter.expanded = countryKey(v.rows[0].country.trayCountry)
	v.catalog(false, results)
	if len(v.rows) != 5 || v.rows[1].server.label != "Авто | Gemini" || v.rows[2].server.group != "Two" {
		t.Fatal("expansion lost unflagged servers")
	}
	v.filter = pickerFilter{query: "АВТО gemini", group: "One"}
	v.catalog(false, results)
	if len(v.rows) != 1 || v.rows[0].server.name != "🌐 Авто | Gemini" {
		t.Fatalf("bad search results: %+v", v.rows)
	}
	v.filter = pickerFilter{query: "netherlands 01"}
	v.catalog(false, results)
	if len(v.rows) != 2 || v.rows[0].server.group != "Two" {
		t.Fatal("expected both subscriptions ordered by ping")
	}
	results[pingKey("One", "🇳🇱 Amsterdam 01")] = engine.PingResult{Latency: time.Microsecond}
	v.catalog(true, results)
	if v.rows[0].server.group != "Two" {
		t.Fatal("row moved during scan")
	}
	v.catalog(false, results)
	if v.rows[0].server.group != "One" {
		t.Fatal("row failed to move after scan")
	}
}

func TestPickerSelectionAndFastestScope(t *testing.T) {
	p, e := panelFastestFixture(t, false)
	e.state.Manual = nil
	for i, name := range []string{"One", "Two"} {
		e.state.Subscriptions = append(e.state.Subscriptions, &config.Subscription{Name: name, Servers: []*share.Server{{Name: "🌐 Авто", Address: "127.0.0.1", Port: 8080 + i}}})
	}
	if err := e.state.Save(); err != nil {
		t.Fatal(err)
	}
	var err error
	e.state, err = config.LoadState(p.t.dir)
	if err != nil {
		t.Fatal(err)
	}
	p.fullScan.finished = time.Now()
	for i, en := range e.state.Entries() {
		p.fullScan.results[pingKey(en.Group, en.Server.Name)] = engine.PingResult{Entry: en, Latency: time.Duration(i+1) * time.Millisecond}
	}
	best, err := p.useMatching(map[string]bool{pingKey("Two", "🌐 Авто"): true}, "Two")
	if err != nil || best.Entry.Group != "Two" {
		t.Fatalf("filtered fastest: %v, %v", best.Entry.Group, err)
	}
	state, err := config.LoadState(p.t.dir)
	if err != nil || state == nil || state.Selected == nil || !state.Selected.Auto || state.Selected.AutoGroup != "Two" {
		t.Fatalf("auto scope: %+v, %v", state, err)
	}
	if !p.t.selectServer("One", "🌐 Авто") {
		t.Fatal("selection failed")
	}
	state, err = config.LoadState(p.t.dir)
	if err != nil || state == nil || state.Selected == nil || state.Selected.Auto || state.Selected.Group != "One" || state.Selected.Name != "🌐 Авто" {
		t.Fatalf("manual selection: %+v, %v", state, err)
	}
}

func TestPickerPreferences(t *testing.T) {
	dir := t.TempDir()
	id := serverID{"Two", "Shared"}
	f := pickerPrefs{Saved: []serverID{id}}
	for i := range 25 {
		f.remember(serverID{"One", fmt.Sprint(i)})
	}
	f.remember(id)
	f.remember(id)
	if err := f.store(dir); err != nil {
		t.Fatal(err)
	}
	var got pickerPrefs
	got.load(dir)
	if !slices.Equal(got.Saved, f.Saved) || len(got.Recent) != 20 || got.Recent[0] != id || got.Recent[1].Name != "24" {
		t.Fatalf("bad picker preferences: %+v", got)
	}
	fi, err := os.Stat(filepath.Join(dir, pickerFile))
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("picker history must be private")
	}
}

func TestPickerWindow(t *testing.T) {
	previous := Version
	Version = "v0.1.4-nightly.20261213.1234.33846a2"
	defer func() { Version = previous }()
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	w.SetPadded(false)
	defer w.Close()
	target := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	p := &panel{t: &tray{dir: t.TempDir(), userT: target, sysT: target}, win: w}
	m := trayModel{selName: "🌐 Авто | Gemini", selGroup: "Two", groups: []trayGroup{{name: "One"}, {name: "Two", servers: []string{"🌐 Авто | Gemini"}}}}
	for i := range 249 {
		g := &m.groups[i%2]
		g.servers = append(g.servers, fmt.Sprintf("🇩🇪 %s %03d", strings.Repeat("Long name ", 6), i))
	}
	v := p.newPicker(m)
	for _, obj := range []fyne.CanvasObject{p.home(m, runStatus{}, false), p.settings(m), v.root} {
		if obj.MinSize().Width > panelWidth {
			t.Errorf("panel overflow: %v", obj.MinSize())
		}
	}
	w.SetContent(v.root)
	w.Resize(fyne.NewSize(panelWidth, v.root.MinSize().Height))
	w.Show()
	pos := a.Driver().AbsolutePositionForObject(v.list)
	test.TapCanvas(w.Canvas(), pos.Add(fyne.NewPos(40, 25)))
	if len(v.matches) != 250 || len(v.rows) != 3 || v.rows[1].server.name != m.selName {
		t.Fatal("country click should expand without selecting")
	}
	test.TapCanvas(w.Canvas(), pos.Add(fyne.NewPos(300, 78)))
	if !slices.Equal(p.prefs.Saved, []serverID{{"Two", m.selName}}) {
		t.Fatal("star did not save the correct server")
	}
	v.search.SetText("Long name")
	v.list.ScrollTo(220)
	w.Canvas().Focus(v.search)
	offset := v.list.GetScrollOffset()
	v.update(m)
	if offset == 0 || v.list.GetScrollOffset() != offset || w.Canvas().Focused() != v.search {
		t.Fatal("scan refresh lost scroll or focus")
	}
	v.search.SetText("авто")
	if len(v.rows) != 1 || v.rows[0].server.group != "Two" {
		t.Fatal("search after scrolling failed")
	}

	// Keyboard navigation between search and list, plus Escape back to home.
	v.search.SetText("")
	p.page, p.picker = "servers", v
	w.Canvas().Focus(v.search)
	v.search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	if w.Canvas().Focused() != v.list {
		t.Fatal("Down from search should focus list")
	}
	// Row 0 is "No country", currently expanded from earlier tap; collapse then re-expand via Return.
	v.list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if v.filter.expanded != "" {
		t.Fatal("Return on expanded country should collapse it")
	}
	v.list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyUp})
	if w.Canvas().Focused() != v.search {
		t.Fatal("Up at top of list should return focus to search")
	}
	v.search.SetText("авто")
	v.search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	v.list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if v.search.Text != "" || w.Canvas().Focused() != v.search {
		t.Fatal("Escape from list with query should clear search and focus it")
	}
	// Highlight a lower row, focus search, narrow to 1 match, then Tab back and Return.
	st, err := config.LoadState(p.t.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Subscriptions = []*config.Subscription{{
		Name:    "Two",
		Servers: []*share.Server{{Name: "🌐 Авто | Gemini", Address: "127.0.0.1", Port: 8080}},
	}}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	v.search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	v.list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	w.Canvas().Focus(v.search)
	v.search.SetText("авто")
	w.Canvas().Focus(v.list)
	v.list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if p.page != "home" {
		t.Fatalf("Return after Tab back to filtered list should select row 0 and go home, got %q", p.page)
	}
	p.show("servers")
	v = p.picker
	v.search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if p.page != "home" {
		t.Fatalf("Escape should go home, got %q", p.page)
	}

	// Long status + detail + >2 groups + empty search must still fit within panelWidth.
	m.groups = append(m.groups, trayGroup{name: "Three Very Long Subscription Name", servers: []string{"🇫🇮 Helsinki 01"}})
	m.busy, m.status = true, "Updating subscriptions and restarting…"
	m.configErr = "very long configuration error message that should truncate"
	m.outdated = true
	m.addrs = []trayAddr{{label: "SOCKS5", addr: "127.0.0.1:1080"}, {label: "HTTP", addr: "127.0.0.1:8080"}}
	v.filter.query = "no-such-server"
	v.update(m)
	for _, obj := range []fyne.CanvasObject{
		p.home(m, runStatus{State: "waiting", Waiting: "network interface en0"}, true),
		p.settings(m),
		v.root,
	} {
		if obj.MinSize().Width > panelWidth {
			t.Errorf("panel overflow with long fields: %v", obj.MinSize())
		}
	}
}

func TestPickerNavigationAcrossUpdates(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	w.SetPadded(false)
	p := &panel{win: w}
	m := trayModel{groups: []trayGroup{
		{name: "One", servers: []string{"Auto", "Turbo", "🇳🇱 AMS1", "🇳🇱 AMS2", "🇳🇱 AMS3"}},
		{name: "Two"}, {name: "Three"}, {name: "Four"},
	}}
	v := p.newPicker(m)
	w.SetContent(v.root)
	w.Resize(fyne.NewSize(panelWidth, v.root.MinSize().Height))
	w.Show()

	v.tabScroll.ScrollToOffset(fyne.NewPos(150, 0))
	offset := v.tabScroll.Offset.X
	v.update(m)
	if offset == 0 || v.tabScroll.Offset.X != offset {
		t.Fatalf("tab offset after refresh = %v, want %v", v.tabScroll.Offset.X, offset)
	}

	// Opening Netherlands collapses the two unassigned rows above it.
	// A second Return should collapse Netherlands, not choose AMS2.
	v.search.TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyDown, fyne.KeyDown, fyne.KeyDown, fyne.KeyReturn} {
		v.list.TypedKey(&fyne.KeyEvent{Name: key})
	}
	if v.list.highlighted != 1 || len(v.rows) != 5 || v.rows[1].country == nil || v.rows[1].country.flag != "🇳🇱" {
		t.Fatalf("expected the expanded Netherlands header at index 1, highlight = %d", v.list.highlighted)
	}
	v.list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if v.filter.expanded != "" || len(v.rows) != 2 {
		t.Fatal("second Return did not collapse Netherlands")
	}
}

func TestPanelToggleAuto(t *testing.T) {
	p, e := panelFastestFixture(t, false)
	target := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	p.t.userT, p.t.sysT = target, target
	e.state.Select(e.state.Entries()[0])
	if err := e.state.Save(); err != nil {
		t.Fatal(err)
	}
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	w := a.NewWindow("panel")
	defer w.Close()
	p.win = w

	p.toggleAuto(true)
	state, err := config.LoadState(p.t.dir)
	if err != nil || state.Selected == nil || !state.Selected.Auto {
		t.Fatalf("toggleAuto(true) = %+v, %v", state.Selected, err)
	}
	p.toggleAuto(false)
	state, err = config.LoadState(p.t.dir)
	if err != nil || state.Selected == nil || state.Selected.Auto {
		t.Fatalf("toggleAuto(false) = %+v, %v", state.Selected, err)
	}
}

func TestConfigErrorTarget(t *testing.T) {
	dir := "/tmp/pr-cfg"
	for _, tc := range []struct {
		err      string
		action   string
		target   string
		isFolder bool
	}{
		{"config.yaml: bad field", "Edit config", filepath.Join(dir, "config.yaml"), false},
		{"state.json: unexpected EOF", "Edit state", filepath.Join(dir, "state.json"), false},
		{"permission denied", "Open folder", dir, true},
	} {
		action, target, isFolder := configErrorTarget(dir, tc.err)
		if action != tc.action || target != tc.target || isFolder != tc.isFolder {
			t.Fatalf("configErrorTarget(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.err, action, target, isFolder, tc.action, tc.target, tc.isFolder)
		}
	}
}

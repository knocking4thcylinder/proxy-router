//go:build cgo && (darwin || linux)

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
	"github.com/knocking4thcylinder/proxy-router/internal/update"
)

// The view gets identifiers and display data only. In particular never
// marshal a subscription, outbound, or state.json into the UI.
type atlasServer struct {
	serverID
	Label, Flag, Country, Latency string
	Saved                         bool
	Recent                        int
}

type atlasRule struct {
	RuleLabel
	Key, Title, Kind, Value string
	Group, Server           string
	Direct, Blocked         bool
}

func atlasItem(e appRouteEdit, entries []config.Entry) atlasRule {
	r := e.route
	item := atlasRule{Key: e.name, Title: e.title(), Kind: "Services", Value: e.title(), Group: r.Group, Server: r.Server, Direct: r.Direct}
	if r.Server != "" {
		_, ok := r.Resolve(entries)
		item.Blocked = !ok
	}
	switch {
	case r.IP != "":
		item.Kind = "IP"
	case r.Process != "":
		item.Kind = "Apps"
		item.Title = strings.TrimSuffix(filepath.Base(r.Process), ".app")
		if isCommandMatcher(r.Process) {
			item.Kind = "CLI"
			item.Title = commandLabel(r.Process)
		}
	}
	return item
}

type atlasState struct {
	Status, Icon, Note, Problem, Revision                   string
	Default                                                 string
	Connected, Foreground, Tun, Busy, Auto, Login, Outdated bool
	Current                                                 serverID
	Rules                                                   []atlasRule
	Servers                                                 []atlasServer
	Addresses                                               map[string]string
}

func (p *panel) atlasState() (atlasState, error) {
	t := p.t
	m := t.model()
	st, live := readRunStatus(t.dir)
	if !live {
		st = runStatus{}
	}
	a := atlasState{
		Status: m.status, Icon: m.icon, Problem: m.actionErr,
		Connected: m.connected, Foreground: m.foreground, Tun: m.tun, Busy: m.busy,
		Auto: m.auto || m.autoSet, Login: m.autostart, Outdated: m.outdated,
		Current:   serverID{m.selGroup, m.selName},
		Default:   "proxy",
		Addresses: map[string]string{}, Rules: []atlasRule{}, Servers: []atlasServer{},
	}
	if cfg, cfgErr := config.Load(t.dir); cfgErr == nil {
		if rules, rulesErr := config.LoadRules(cfg.RulesPath()); rulesErr == nil {
			a.Default = rules.Default
		}
	}
	if m.configErr != "" {
		a.Problem = m.configErr
	}
	for _, addr := range m.addrs {
		a.Addresses[addr.label] = addr.addr
	}
	routes, err := config.LoadAppRoutes(t.dir)
	if err != nil {
		a.Problem = err.Error()
		routes = config.AppRoutes{}
	} else {
		a.Revision = routes.Revision()
	}
	a.Note, _ = appStatus(m.tun, st, routes)
	if live && st.Mode == "tun" && st.State == "running" && st.AppRevision == a.Revision && a.Revision != "" && st.BlockedApps == 0 {
		a.Note = fmt.Sprintf("%d rules live", len(routes))
		if len(routes) == 1 {
			a.Note = "1 rule live"
		}
	}
	if !m.tun {
		a.Note = "Proxy only · Rules paused"
	}
	if a.Revision == "" {
		a.Note = "Can’t read routing rules"
	}
	if m.busy || m.foreground || m.icon == "waiting" || m.icon == "alert" {
		a.Note = m.status
	}
	state, err := config.LoadState(t.dir)
	if err != nil {
		a.Problem = err.Error()
		return a, nil
	}
	labels, err := loadRuleLabels(t.dir)
	if err != nil {
		a.Problem = err.Error()
		a.Revision = ""
	} else if a.Revision != "" {
		a.Revision = labels.revision(routes)
	}
	entries := state.Entries()
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		item := atlasItem(appRouteEdit{key, routes[key]}, entries)
		item.RuleLabel = labels[key]
		a.Rules = append(a.Rules, item)
	}
	cache := loadPingCache(t.dir)
	for _, en := range entries {
		id := serverID{en.Group, en.Server.Name}
		flag, label := panelLabel(id.Name)
		s := atlasServer{serverID: id, Label: label, Flag: flag, Country: panelCountryName(flag), Saved: slices.Contains(p.prefs.Saved, id), Recent: slices.Index(p.prefs.Recent, id)}
		if rec, ok := cache.Records[pingKey(id.Group, id.Name)]; ok && time.Since(rec.At) < pingCacheFresh && rec.Server == serverFingerprint(en.Server) {
			if rec.Err != "" {
				s.Latency = "Failed"
			} else {
				s.Latency = fmt.Sprintf("%d ms", rec.Latency.Milliseconds())
			}
		}
		a.Servers = append(a.Servers, s)
	}
	return a, nil
}

type atlasRequest struct {
	RuleLabel
	PreviousSection                    string
	Action, Kind, Value, Key, Revision string
	Group, Name                        string
	Enabled, Direct                    bool
}

func setAtlasDefault(dir, value string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	rules, err := config.LoadRules(cfg.RulesPath())
	if err != nil {
		return err
	}
	rules.Default = value
	data, err := os.ReadFile(cfg.RulesPath())
	if err != nil {
		return err
	}
	linePattern := regexp.MustCompile(`(?m)^(\s*default\s*:\s*)([^\r\n#]*)(.*)$`)
	updated := linePattern.ReplaceAllString(string(data), `${1}`+value+`${3}`)
	if updated == string(data) && !linePattern.Match(data) {
		updated = string(data)
		if len(updated) > 0 && !strings.HasSuffix(updated, "\n") {
			updated += "\n"
		}
		updated += "default: " + value + "\n"
	}
	return config.WriteFileAtomic(cfg.RulesPath(), []byte(updated), 0600)
}

func (q atlasRequest) draft() (appRouteEdit, error) {
	switch q.Kind {
	case "Preset":
		if slices.Contains(config.AppPresets(), q.Value) {
			return appRouteEdit{name: q.Value}, nil
		}
	case "Services":
		return (appRouteDraft{kind: domainMatch, value: q.Value}).edit()
	case "Apps":
		return (appRouteDraft{kind: processMatch, value: q.Value}).edit()
	case "CLI":
		return (appRouteDraft{kind: commandMatch, value: commandMatcher(q.Value)}).edit()
	case "IP":
		return (appRouteDraft{kind: ipMatch, value: q.Value}).edit()
	}
	return appRouteEdit{}, errors.New("Unknown match type")
}

func (p *panel) atlasAction(q atlasRequest) (any, error) {
	t := p.t
	switch q.Action {
	case "state":
		return p.atlasState()
	case "resources":
		images := map[string][]byte{}
		names := []string{"on", "off", "waiting"}
		for _, name := range quickServices {
			names = append(names, "app-"+strings.ToLower(name))
		}
		for _, name := range names {
			images[name], _ = trayIcons.ReadFile("icons/" + name + ".png")
		}
		return images, nil
	case "catalog":
		catalog := loadCatalog(domainCachePath())
		domains := map[string][]string{}
		for _, name := range config.AppPresets() {
			domains[name] = catalog.Domains(name)
		}
		return domains, nil
	case "apps":
		return append([]desktopApp{}, listDesktopApps()...), nil
	case "commands":
		return append([]desktopApp{}, listCommands()...), nil
	case "save", "delete", "section", "sectionTarget":
		return nil, q.changeRule(t.dir)
	case "validate":
		edit, err := q.draft()
		if err != nil {
			return nil, err
		}
		return atlasItem(edit, nil), nil
	case "login":
		return nil, setTrayAutostart(q.Enabled, t.exe, t.dir)
	case "folder":
		openFolder(t.dir)
	case "config":
		openText(filepath.Join(t.dir, "config.yaml"))
	case "log":
		openText(logPath(t.dir))
	case "rules":
		e, err := loadFromDir(t.dir)
		if err != nil {
			return nil, err
		}
		openText(e.cfg.RulesPath())
	case "auto":
		e, err := loadFromDir(t.dir)
		if err != nil {
			return nil, err
		}
		if e.state.Selected == nil {
			return nil, errors.New("Choose a server first")
		}
		e.state.Selected.Auto = q.Enabled
		return nil, e.state.Save()
	case "favorite", "select":
		id := serverID{q.Group, q.Name}
		if q.Action == "select" {
			if !t.selectServer(id.Group, id.Name) {
				return nil, errors.New("Could not select that server")
			}
			if err := setAtlasDefault(t.dir, "proxy"); err != nil {
				return nil, err
			}
			p.prefs.remember(id)
		} else {
			p.prefs.Saved = slices.DeleteFunc(p.prefs.Saved, func(s serverID) bool { return s == id })
			if q.Enabled {
				p.prefs.Saved = append(p.prefs.Saved, id)
			}
		}
		return nil, p.prefs.store(t.dir)
	case "default":
		value := "proxy"
		if q.Direct {
			value = "direct"
		}
		return nil, setAtlasDefault(t.dir, value)
	case "fastest":
		t.run("Testing servers…", false, "use", "--fastest")
	case "ping":
		e, err := loadFromDir(t.dir)
		if err != nil {
			return nil, err
		}
		if t.beginAction("Testing servers…") {
			go func() {
				defer t.endAction()
				opts, _ := e.pingOptions(16)
				opts.DownloadURL = ""
				results := engine.Ping(context.Background(), e.state.Entries(), opts)
				saveScanCache(t.dir, results, false, time.Now())
			}()
		}
	case "check":
		latest := panelLatest(update.NewClient(), buildChannel())
		if latest == "" {
			return nil, errors.New("Could not check for updates")
		}
		if update.Compare(latest, version()) > 0 {
			return latest, nil
		}
		return "", nil
	case "power", "mode", "update", "restart":
		m := t.model()
		if m.busy {
			return nil, errors.New("An action is already running")
		}
		if q.Action == "update" {
			t.manualUpdate(m.outdated)
			break
		}
		if m.foreground {
			return nil, errors.New("Stop the terminal session first")
		}
		if q.Action == "power" && m.connected {
			t.run("Disconnecting…", m.needRoot, "stop")
			break
		}
		if m.configErr != "" {
			return nil, errors.New(m.configErr)
		}
		if q.Action == "restart" {
			t.run("Restarting…", m.needRoot || m.tun, "restart")
			break
		}
		if q.Action == "mode" {
			if m.tun == q.Enabled {
				break
			}
			if !m.connected {
				t.mu.Lock()
				t.wantTUN = &q.Enabled
				t.mu.Unlock()
				break
			}
			t.run("Switching mode…", true, "start", modeFlag(q.Enabled))
		} else {
			t.run("Connecting…", m.needRoot, "start", modeFlag(m.tun))
		}
	default:
		return nil, errors.New("Unknown panel action")
	}
	return nil, nil
}

func (p *panel) atlasJSON(data []byte) []byte {
	var q atlasRequest
	var result any
	err := json.Unmarshal(data, &q)
	if err == nil {
		result, err = p.atlasAction(q)
	}
	if err != nil {
		result = map[string]string{"Error": err.Error()}
	}
	b, _ := json.Marshal(result)
	return b
}

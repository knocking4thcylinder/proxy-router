//go:build windows || (cgo && (darwin || linux))

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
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
	UpdateSeconds                                           int64 `json:",omitempty"`
	Status, Icon, Note, Problem, Revision                   string
	ProxyError                                              string `json:",omitempty"`
	Default                                                 string
	Connected, Foreground, Tun, Busy, Auto, Experimental, Login, Outdated bool
	Current                                                 serverID
	Rules                                                   []atlasRule
	Subscriptions                                           []atlasSubscription
	Servers                                                 []atlasServer
	Addresses                                               map[string]string
}

func populateAtlas(a atlasState, dir string, prefs pickerPrefs, routes config.AppRoutes) (atlasState, error) {
	state, err := config.LoadState(dir)
	if err != nil {
		a.Subscriptions = []atlasSubscription{}
		a.Problem = err.Error()
		return a, nil
	}
	labels, err := loadRuleLabels(dir)
	if err != nil {
		a.Problem = err.Error()
		a.Revision = ""
	} else if a.Revision != "" {
		a.Revision = labels.revision(routes)
	}
	if exp := panelExperimental(dir); exp != nil {
		a.Experimental = *exp
	} else {
		a.Experimental = a.Auto
	}
	entries := state.Entries()
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		item := atlasItem(appRouteEdit{key, routes[key]}, entries)
		item.RuleLabel = labels[key]
		a.Rules = append(a.Rules, item)
	}
	a.Subscriptions = atlasSubscriptions(state, a.Default, a.Rules)
	cache := loadPingCache(dir)
	for _, en := range entries {
		id := serverID{en.Group, en.Server.Name}
		flag, label := panelLabel(id.Name)
		s := atlasServer{serverID: id, Label: label, Flag: flag, Country: panelCountryName(flag), Saved: slices.Contains(prefs.Saved, id), Recent: slices.Index(prefs.Recent, id)}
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

// Only change the route after the scan has saved a working selection.
func (p *panel) fastestSelected(dir string) error {
	state, err := config.LoadState(dir)
	if err != nil {
		return err
	}
	cur, ok := state.Current()
	if !ok {
		return errors.New("No server selected by scan")
	}
	if err = setAtlasDefault(dir, "proxy"); err != nil {
		return err
	}
	p.prefs.remember(serverID{cur.Group, cur.Server.Name})
	return p.prefs.store(dir)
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

func (q atlasRequest) applyAtlas(dir string, prefs *pickerPrefs, selectServer func(string, string) bool) (any, error) {
	switch q.Action {
	case "subAdd", "subUpdate", "subUpdateAll", "subRemove":
		return nil, q.changeSubscription(dir)
	case "mode":
		return nil, savePanelMode(dir, q.Enabled)
	case "catalog":
		catalog := loadCatalog(domainCachePath())
		domains := map[string][]string{}
		for _, name := range config.AppPresets() {
			domains[name] = catalog.Domains(name)
		}
		return domains, nil
	case "save", "delete", "section", "sectionTarget":
		return nil, q.changeRule(dir)
	case "validate":
		edit, err := q.draft()
		if err != nil {
			return nil, err
		}
		return atlasItem(edit, nil), nil
	case "experimental":
		if err := savePanelExperimental(dir, q.Enabled); err != nil {
			return nil, err
		}
		if !q.Enabled {
			e, err := loadFromDir(dir)
			if err != nil {
				return nil, err
			}
			if e.state.Selected != nil && e.state.Selected.Auto {
				e.state.Selected.Auto = false
				return nil, e.state.Save()
			}
		}
		return nil, nil
	case "auto":
		e, err := loadFromDir(dir)
		if err != nil {
			return nil, err
		}
		if e.state.Selected == nil {
			return nil, errors.New("Choose a server first")
		}
		if q.Enabled {
			if exp := panelExperimental(dir); (exp != nil && !*exp) || (exp == nil && !e.state.Selected.Auto) {
				return nil, errors.New("Enable experimental features first")
			}
		}
		e.state.Selected.Auto = q.Enabled
		return nil, e.state.Save()
	case "favorite", "select":
		id := serverID{q.Group, q.Name}
		if q.Action == "select" {
			if !selectServer(id.Group, id.Name) {
				return nil, errors.New("Could not select that server")
			}
			if err := setAtlasDefault(dir, "proxy"); err != nil {
				return nil, err
			}
			prefs.remember(id)
		} else {
			prefs.Saved = slices.DeleteFunc(prefs.Saved, func(s serverID) bool { return s == id })
			if q.Enabled {
				prefs.Saved = append(prefs.Saved, id)
			}
		}
		return nil, prefs.store(dir)
	case "default":
		value := "proxy"
		if q.Direct {
			value = "direct"
		}
		return nil, setAtlasDefault(dir, value)
	case "check":
		channel, err := panelChannel(dir)
		if err != nil {
			return nil, err
		}
		client, err := updateClient(dir)
		if err != nil {
			return nil, err
		}
		latest := panelLatest(client, channel)
		if latest == "" {
			return nil, errors.New("Could not check for updates")
		}
		if update.Compare(latest, version()) > 0 {
			return latest, nil
		}
		return "", nil
	default:
		return nil, errors.New("Unknown panel action")
	}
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

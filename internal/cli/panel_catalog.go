//go:build cgo && (linux || darwin)

package cli

import (
	"cmp"
	"slices"
	"strings"

	"github.com/knocking4thcylinder/proxy-router/internal/engine"
)

func (p *panel) savePrefs() {
	if err := p.prefs.store(p.t.dir); err != nil {
		notify("Couldn't save server preferences", err.Error())
	}
}

type pickerFilter struct {
	group, query, scope, expanded string
	flat, byName                  bool
}

type pickerRow struct {
	country *panelCountry
	server  trayServer
}

func (s trayServer) id() serverID { return serverID{s.group, s.name} }

func (s trayServer) key() string { return pingKey(s.group, s.name) }

func (f pickerFilter) grouped() bool {
	return !f.flat && f.scope == "" && strings.TrimSpace(f.query) == ""
}

// All views filter the same catalog. In particular a missing flag is a
// first-class group even for short subscriptions and single-country lists.
func (f pickerFilter) matches(groups []trayGroup, prefs pickerPrefs) []trayServer {
	var out []trayServer
	terms := strings.Fields(strings.ToLower(f.query))
	names := map[string]string{}
	for _, g := range groups {
		if f.group != "" && g.name != f.group {
			continue
		}
		for _, name := range g.servers {
			flag, label := panelLabel(name)
			s := trayServer{g.name, name, label}
			if f.scope == "Saved" && !slices.Contains(prefs.Saved, s.id()) || f.scope == "Recent" && !slices.Contains(prefs.Recent, s.id()) {
				continue
			}
			if len(terms) > 0 {
				if _, ok := names[flag]; !ok {
					names[flag] = panelCountryName(flag)
				}
				haystack := strings.ToLower(strings.Join([]string{name, g.name, names[flag], flagCode(flag)}, " "))
				if slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(haystack, term) }) {
					continue
				}
			}
			out = append(out, s)
		}
	}
	return out
}

func latencyOrder(a, b engine.PingResult) int {
	rank := func(r engine.PingResult) int {
		if r.Err != nil {
			return 2
		}
		if r.Latency == 0 {
			return 1
		}
		return 0
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Latency, b.Latency))
}

// Retain the last displayed order during a scan. Newly discovered entries
// follow the existing ones until all measurements are in.
func (v *serverPicker) catalog(testing bool, results map[string]engine.PingResult) {
	f, p := v.filter, v.p
	servers := f.matches(v.model.groups, p.prefs)
	slices.SortStableFunc(servers, func(a, b trayServer) int {
		if f.scope == "Recent" {
			return cmp.Compare(slices.Index(p.prefs.Recent, a.id()), slices.Index(p.prefs.Recent, b.id()))
		}
		if f.byName {
			return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label))
		}
		if testing && v.ranks != nil {
			return cmp.Compare(v.rank(a), v.rank(b))
		}
		return latencyOrder(results[a.key()], results[b.key()])
	})
	v.ranks = make(map[serverID]int, len(servers))
	for i, s := range servers {
		v.ranks[s.id()] = i
	}
	v.matches = servers
	v.rows = nil
	if !f.grouped() {
		for _, s := range servers {
			v.rows = append(v.rows, pickerRow{server: s})
		}
		return
	}
	var groups []panelCountry
	index := map[string]int{}
	for _, s := range servers {
		flag, _ := splitFlag(s.name)
		i, ok := index[flag]
		if !ok {
			i = len(groups)
			index[flag] = i
			groups = append(groups, panelCountry{trayCountry: trayCountry{flag: flag, name: panelCountryName(flag)}})
		}
		c := &groups[i]
		c.servers = append(c.servers, s)
		c.selected = c.selected || s.group == v.model.selGroup && s.name == v.model.selName
		if r, ok := results[s.key()]; ok {
			c.tested++
			if r.Err == nil {
				if c.working == 0 || r.Latency < c.best.Latency {
					c.best = r
				}
				c.working++
			}
		}
	}
	var ok, dead []panelCountry
	for _, c := range groups {
		if c.working == 0 && c.tested == len(c.servers) {
			dead = append(dead, c)
		} else {
			ok = append(ok, c)
		}
	}
	if testing && p.order != nil {
		ok, dead = freezeCountries(p.order, ok, dead)
	}
	p.order = countryOrder(ok, dead)
	groups = append(ok, dead...)
	slices.SortStableFunc(groups, func(a, b panelCountry) int {
		if a.flag == "" || b.flag == "" {
			return cmp.Compare(a.flag, b.flag)
		}
		if f.byName {
			return strings.Compare(a.name, b.name)
		}
		return 0
	})
	for i := range groups {
		c := &groups[i]
		v.rows = append(v.rows, pickerRow{country: c})
		if f.expanded == countryKey(c.trayCountry) {
			for _, s := range c.servers {
				v.rows = append(v.rows, pickerRow{server: s})
			}
		}
	}
}

func (v *serverPicker) rank(s trayServer) int {
	if i, ok := v.ranks[s.id()]; ok {
		return i
	}
	return len(v.ranks)
}

package config

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestAppRoutesStorage(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadAppRoutes(dir)
	if err != nil || len(a) != 0 {
		t.Fatal(a, err)
	}
	a["Gemini"] = AppRoute{Group: "My VPN", Server: "First"}
	a["YouTube"] = AppRoute{Group: "manual", Server: "Second"}
	a["process:curl"] = AppRoute{Group: "manual", Server: "Second", Process: "curl"}
	if err := a.Save(dir); err != nil {
		t.Fatal(err)
	}
	b, err := LoadAppRoutes(dir)
	if err != nil || !maps.Equal(a, b) || a.Revision() != b.Revision() {
		t.Fatalf("round trip: %v %v", b, err)
	}
	delete(b, "YouTube")
	if a.Revision() == b.Revision() {
		t.Fatal("change did not affect revision")
	}
	path := filepath.Join(dir, AppRoutesFile)
	for _, raw := range []string{
		"null", "{} {}",
		`{"Geminii":{"server":"A","group":"g"}}`,
		`{"Gemini":{"server":"A","group":"g","domain":"example.com"}}`,
		`{"test":{"server":"A","group":"g","process":" "}}`,
		`{"YouTube":{"group":"a","server":"B","other":1}}`,
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadAppRoutes(dir); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestAppDomain(t *testing.T) {
	for _, bad := range []string{"https://example.com", "*.test.com", "127.0.0.1", "abc", ".foo..com", "foo.com/", "foo.com:443", "geosite:youtube", "a b.com"} {
		if _, err := AppDomain(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if got, err := AppDomain("  TÉST.com. "); err != nil || got != "xn--tst-bma.com" {
		t.Fatal(got, err)
	}
}

func TestAppRoutesExactServerAndPriority(t *testing.T) {
	state := &State{Manual: []*share.Server{{Name: "B"}, {Name: "A"}}}
	base := &Rules{Default: "proxy", Rules: []Rule{{Name: "manual rule", Outbound: "block", Port: StringList{"123"}}}}
	a := AppRoutes{
		"Gemini":                   {Group: "manual", Server: "A"},
		"YouTube":                  {Group: "manual", Server: "B"},
		"process:browser":          {Group: "manual", Server: "B", Process: "browser"},
		"domain:google.com":        {Group: "manual", Server: "B", Domain: "google.com"},
		"domain:gemini.google.com": {Group: "manual", Server: "A", Domain: "gemini.google.com"},
	}
	rules, notes := a.Apply(base, state)
	if len(notes) != 0 || len(base.Rules) != 1 || len(rules.Rules) != 6 {
		t.Fatalf("rules %v, notes %v", rules, notes)
	}
	for i, want := range []string{"manual rule", "App · domain:gemini.google.com", "App · domain:google.com", "App · Gemini", "App · YouTube", "App · process:browser"} {
		r := rules.Rules[i]
		if r.Name != want || i > 0 && (len(r.Inbound) != 1 || r.Inbound[0] != "tun") {
			t.Fatalf("rule %d: %+v", i, r)
		}
	}
	if rules.Rules[3].Outbound != "server:2" {
		t.Fatal(rules.Rules[3])
	}
	state.Manual[0], state.Manual[1] = state.Manual[1], state.Manual[0]
	rules, _ = a.Apply(base, state)
	if rules.Rules[3].Outbound != "server:1" {
		t.Fatal("did not follow reorder")
	}
	a = AppRoutes{"Gemini": a["Gemini"]}
	for _, manual := range [][]*share.Server{{{Name: "A2"}}, {{Name: "A"}, {Name: "A"}}} {
		state.Manual = manual
		state.Subscriptions = []*Subscription{{Name: "another", Servers: []*share.Server{{Name: "A"}}}}
		rules, notes = a.Apply(base, state)
		if rules.Rules[1].Outbound != "block" || len(notes) != 1 {
			t.Fatal("must not silently switch to another server", rules, notes)
		}
	}
}

func TestAppIPAndDirect(t *testing.T) {
	for in, want := range map[string]string{
		" 203.0.113.1/32 ": "203.0.113.1", "203.0.113.0/24": "203.0.113.0/24",
		"2001:DB8::a/128": "2001:db8::a", "2001:db8::/64": "2001:db8::/64",
	} {
		if got, err := AppIP(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "host.test", "geoip:private", "1.2.3.4:53", "192.0.2.1/24", "fe80::1%en0", "::/129", "10.0.0.0/33"} {
		if _, err := AppIP(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, r := range []AppRoute{
		{}, {Direct: true, Group: "g"}, {Direct: true, Server: "A"}, {Direct: true, Group: "g", Server: "A"},
		{Direct: true, IP: "bad"}, {Direct: true, IP: "203.0.113.1", Domain: "example.com"},
	} {
		if (AppRoutes{"custom": r}).validate() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	dir := t.TempDir()
	a := AppRoutes{"Telegram": {Direct: true}, "test": {IP: "2001:db8::/32", Direct: true}}
	if err := a.Save(dir); err != nil {
		t.Fatal(err)
	}
	b, err := LoadAppRoutes(dir)
	if err != nil || !maps.Equal(a, b) {
		t.Fatal(b, err)
	}
}

func TestAppCatalog(t *testing.T) {
	seen := map[string]string{}
	for _, name := range AppPresets() {
		domains := AppDomains(name)
		if len(domains) == 0 {
			t.Fatal(name)
		}
		for _, host := range domains {
			if got, err := AppDomain(host); err != nil || got != host {
				t.Errorf("%s: %q", name, host)
			}
			if other, found := seen[host]; found {
				t.Errorf("%s also belongs to %s", host, other)
			}
			seen[host] = name
		}
	}
}

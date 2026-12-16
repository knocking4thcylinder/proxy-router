package tun

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSyncSupplementalDNS(t *testing.T) {
	shown := "<dictionary> {\n  ServerAddresses : <array> {\n    0 : 198.18.0.53\n  }\n  SupplementalMatchDomains : <array> {\n    0 : \n  }\n  SupplementalMatchOrders : <array> {\n    0 : 150000\n  }\n}\n"
	for _, tc := range []struct {
		name, current string
		wantWrite     bool
	}{
		{"missing", "  No such key\n", true},
		{"current", shown, false},
		{"wrong match order", strings.Replace(shown, "0 : 150000\n", "0 : 1\n", 1), true},
		{"ignored service order", strings.Replace(shown, "SupplementalMatchOrders : <array> {\n    0 : 150000\n  }", "SearchOrder : 1", 1), true},
		{"domain restricted", strings.Replace(shown, "0 : \n", "0 : example.com\n", 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrote := false
			fakeTools(t, func(cmd string) (string, error) {
				switch cmd {
				case "scutil --dns":
					return "", nil
				case "scutil <<show " + tunDNSKey + "\n":
					return tc.current, nil
				case "scutil <<" + tunDNSScript:
					wrote = true
					return "", nil
				default:
					return "", errors.New("unexpected command: " + cmd)
				}
			})
			if err := syncSupplementalDNS(); err != nil || wrote != tc.wantWrite {
				t.Fatalf("write=%v, err=%v", wrote, err)
			}
		})
	}
}

func TestMagicDNSState(t *testing.T) {
	for _, tc := range []struct {
		name, resolvers string
		active, global  bool
	}{
		{
			name: "global tunnel resolver",
			resolvers: "resolver #1\n nameserver[0] : 100.100.100.100\n" +
				" flags : Supplemental, Request A records\n if_index : 33 (utun10)\n",
			active: true, global: true,
		},
		{
			name: "scoped tunnel resolver",
			resolvers: "resolver #1\n nameserver[0] : fd7a:115c:a1e0::53\n" +
				" flags : Supplemental\n if_index : 33 (utun10)\n domain : tail123.ts.net.\n",
			active: true, global: false,
		},
		{
			name: "network-extension global resolver",
			resolvers: "resolver #1\n nameserver[0] : 100.100.100.100\n" +
				" flags : Supplemental, Request A records\n",
			active: true, global: true,
		},
		{
			name: "explicit catch-all domain",
			resolvers: "resolver #1\n nameserver[0] : 100.100.100.100\n" +
				" if_index : 33 (utun10)\n domain : .\n",
			active: true, global: true,
		},
		{
			name: "scoped query section is ignored",
			resolvers: "DNS configuration\nresolver #1\n" +
				" nameserver[0] : 100.100.100.100\n if_index : 33 (utun10)\n" +
				" domain : tail123.ts.net.\n" +
				"DNS configuration (for scoped queries)\nresolver #2\n" +
				" nameserver[0] : 100.100.100.100\n if_index : 33 (utun10)\n" +
				" flags : Scoped, Request A records\n",
			active: true, global: false,
		},
		{
			name:      "manual physical resolver",
			resolvers: "resolver #1\n nameserver[0] : 100.100.100.100\n if_index : 4 (en0)\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active, global := magicDNSState(tc.resolvers)
			if active != tc.active || global != tc.global {
				t.Fatalf("state = (%v, %v), want (%v, %v)", active, global, tc.active, tc.global)
			}
		})
	}
}

func TestSupplementalDNSYieldsToGlobalMagicDNS(t *testing.T) {
	var removed bool
	fakeTools(t, func(cmd string) (string, error) {
		if cmd == "scutil <<show "+tunDNSKey+"\n" {
			return "<dictionary> {\n ServerAddresses : <array> {\n  0 : 198.18.0.53\n }\n}\n", nil
		}
		if cmd == "scutil <<remove "+tunDNSKey+"\n" {
			removed = true
			return "", nil
		}
		return "", errors.New("unexpected command: " + cmd)
	})
	if err := syncSupplementalDNSFor(true); err != nil {
		t.Fatal(err)
	}
	if !removed {
		t.Fatal("global MagicDNS must remove the competing catch-all")
	}
}

func TestSupplementalDNSAlreadyAbsentDoesNotChurn(t *testing.T) {
	var removed bool
	fakeTools(t, func(cmd string) (string, error) {
		if cmd == "scutil <<show "+tunDNSKey+"\n" {
			return "No such key\n", nil
		}
		if strings.HasPrefix(cmd, "scutil <<remove "+tunDNSKey) {
			removed = true
		}
		return "", nil
	})
	if err := syncSupplementalDNSFor(true); err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("must not remove an already absent resolver")
	}
}

func TestTUNDNSOrderLeavesGlobalMagicDNSFirst(t *testing.T) {
	if !(100000 < tunDNSOrder && tunDNSOrder < 200000) {
		t.Fatalf("tun DNS order = %d, want between Tailscale and the network resolver", tunDNSOrder)
	}
}

func TestParseScutil(t *testing.T) {
	out := `<dictionary> {
  SearchDomains : <array> {
    0 : lan
  }
  ServerAddresses : <array> {
    0 : 192.168.1.1
    1 : fd00::1
  }
  Nested : <dictionary> {
    Inner : <array> {
      0 : x
    }
  }
  PrimaryService : 6F1B2A3C-0000-4000-8000-000000000001
}
`
	d, ok := parseScutil(out)
	if !ok {
		t.Fatal("not parsed")
	}
	if !slices.Equal(d["ServerAddresses"], []string{"192.168.1.1", "fd00::1"}) || d["PrimaryService"][0] != "6F1B2A3C-0000-4000-8000-000000000001" {
		t.Fatalf("got %v", d)
	}
	if len(d["Nested"]) != 0 || len(d["Inner"]) != 0 {
		t.Fatalf("nested values leaked: %v", d)
	}
	if _, ok := parseScutil("  No such key\n"); ok {
		t.Fatal("missing key parsed")
	}
}

func TestDNSBackupRoundTrip(t *testing.T) {
	b := dnsBackup{Service: "ABC-123", HadKey: true, Servers: []string{"192.168.1.1", "not an address\nset x", "fd00::1"}}
	script := backupScript(b)
	if strings.Contains(script, "not an address") || !strings.Contains(script, "d.add Servers * 192.168.1.1 fd00::1\n") {
		t.Fatalf("script:\n%s", script)
	}
	// What scutil prints for the dictionary the script stores.
	shown := "<dictionary> {\n  HadKey : 1\n  Servers : <array> {\n    0 : 192.168.1.1\n    1 : fd00::1\n  }\n  Service : ABC-123\n}\n"
	got, ok := parseBackup(shown)
	if !ok || got.Service != "ABC-123" || !got.HadKey || !slices.Equal(got.Servers, []string{"192.168.1.1", "fd00::1"}) {
		t.Fatalf("got %+v %v", got, ok)
	}
	if _, ok := parseBackup("<dictionary> {\n  Service : x/../y\n}\n"); ok {
		t.Fatal("bad service ID accepted")
	}
}

func TestDNSScripts(t *testing.T) {
	key := "Setup:/Network/Service/ABC/DNS"
	if got := applyDNSScript("ABC"); got != "d.init\nget "+key+"\nd.add ServerAddresses * 198.18.0.53\nset "+key+"\n" {
		t.Fatalf("apply:\n%s", got)
	}
	for _, c := range []struct {
		b    dnsBackup
		want string
	}{
		{dnsBackup{Service: "ABC"}, "remove " + key + "\n"},
		{dnsBackup{Service: "ABC", HadKey: true, Servers: []string{"1.1.1.1"}}, "d.add ServerAddresses * 1.1.1.1\nset " + key},
		{dnsBackup{Service: "ABC", HadKey: true}, "d.remove ServerAddresses\nset " + key},
	} {
		got := restoreDNSScript(c.b)
		if !strings.Contains(got, c.want) || !strings.HasSuffix(got, "remove "+dnsBackupKey+"\n") {
			t.Errorf("%+v:\n%s", c.b, got)
		}
	}
}

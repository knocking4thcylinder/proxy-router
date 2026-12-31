//go:build darwin

package tun

import (
	"errors"
	"strings"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/netif"
)

// stubScoped points the netif lookups at canned answers and records every
// command, so the tests see what syncScoped does without touching the
// system. It returns the recorded commands and puts everything back.
func stubScoped(t *testing.T, up func(family, exclude string) (string, string, error), scoped func(family, iface string) ([]string, error)) (*[]string, func()) {
	t.Helper()
	oldUp, oldScoped, oldRun := uplink, scopedDefaults, runTool
	uplink = func(family, exclude string) (netif.Route, error) {
		iface, gateway, err := up(family, exclude)
		return netif.Route{Iface: iface, Addr: gateway, Gateway: true}, err
	}
	scopedDefaults = scoped
	var cmds []string
	runTool = func(stdin, name string, args ...string) (string, error) {
		cmds = append(cmds, strings.Join(append([]string{name}, args...), " "))
		return "", nil
	}
	mu.Lock()
	savedAdded := added
	added = map[string]scopedDefault{}
	mu.Unlock()
	return &cmds, func() {
		uplink, scopedDefaults, runTool = oldUp, oldScoped, oldRun
		mu.Lock()
		added = savedAdded
		mu.Unlock()
	}
}

// en0Only answers for an IPv4 uplink only, like a network without IPv6.
func en0Only(gw string) func(family, exclude string) (string, string, error) {
	return func(family, exclude string) (string, string, error) {
		if family == "inet6" {
			return "", "", errors.New("no inet6 default route")
		}
		return "en0", gw, nil
	}
}

func wantCmds(t *testing.T, cmds *[]string, want ...string) {
	t.Helper()
	if got := strings.Join(*cmds, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("commands:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestCapturePreservesExitNodeRoutes(t *testing.T) {
	commands, done := stubScoped(t, en0Only("192.168.1.10"), nil)
	defer done()
	uplink = func(family, exclude string) (netif.Route, error) {
		if family == "inet6" {
			return netif.Route{}, errors.New("no IPv6 uplink")
		}
		return netif.Route{Iface: "en0", Addr: "192.168.1.10", Scoped: true, Gateway: true}, nil
	}
	record := runTool
	var installed bool
	var rules string
	runTool = func(stdin, name string, args ...string) (string, error) {
		if name == "netstat" && installed {
			if args[len(args)-1] == "inet6" {
				return "::/1 ::1 URS lo0\n8000::/1 ::1 URS lo0\n", nil
			}
			return "default link#33 UCSg utun10\n100.64/10 link#33 UCS utun10\n0/1 utun99 USc utun99\n128.0/1 utun99 USc utun99\n", nil
		}
		if name == "pfctl" && stdin != "" {
			rules = stdin
		}
		if name == "route" || name == "pfctl" {
			return record(stdin, name, args...)
		}
		return "", nil
	}
	options := NewOptions("utun99", false, true, []string{"100.64.0.0/10"})
	if err := Up(options); err != nil {
		t.Fatal(err)
	}
	installed = true
	if err := Sync(options); err != nil {
		t.Fatal(err)
	}
	Down(options, false)
	removeStaleScoped()
	if !strings.Contains(rules, "pass out quick inet from any to { 100.64.0.0/10 }") || strings.Contains(rules, "on utun8 ") {
		t.Fatalf("expected a destination exemption, not a tunnel-wide bypass:\n%s", rules)
	}
	wantCmds(t, commands,
		"pfctl -s info", "pfctl -E", "pfctl -a "+pfAnchor+" -f -",
		"route -q -n add -inet -net 0.0.0.0/1 -interface utun99",
		"route -q -n add -inet -net 128.0.0.0/1 -interface utun99",
		"route -q -n add -inet6 -net ::/1 ::1 -reject",
		"route -q -n add -inet6 -net 8000::/1 ::1 -reject",
		"route -q -n delete -inet -net 0.0.0.0/1",
		"route -q -n delete -inet -net 128.0.0.0/1",
		"route -q -n delete -inet6 -net ::/1",
		"route -q -n delete -inet6 -net 8000::/1",
		"pfctl -a "+pfAnchor+" -F all",
	)
}

func TestSyncScopedReaddsVanishedRoute(t *testing.T) {
	// macOS dropped the route on sleep/wake, but the in-memory record
	// still claims it's there: the Sync must notice and re-add it.
	cmds, done := stubScoped(t, en0Only("192.168.1.10"), func(family, iface string) ([]string, error) {
		return nil, nil // nothing scoped to en0 anymore
	})
	defer done()
	mu.Lock()
	added["inet"] = scopedDefault{"en0", "192.168.1.10"}
	mu.Unlock()

	if err := syncScoped("utun99"); err != nil {
		t.Fatal(err)
	}
	wantCmds(t, cmds, "route -q -n add -inet default 192.168.1.10 -ifscope en0")
}

func TestSyncScopedReplacesStaleGateway(t *testing.T) {
	// A crashed run left a scoped default with the old gateway: it must
	// be deleted, not trusted ("File exists" used to leave it alone).
	cmds, done := stubScoped(t, en0Only("192.168.1.10"), func(family, iface string) ([]string, error) {
		return []string{"192.168.1.1"}, nil
	})
	defer done()

	if err := syncScoped("utun99"); err != nil {
		t.Fatal(err)
	}
	wantCmds(t, cmds,
		"route -q -n delete -inet default 192.168.1.1 -ifscope en0",
		"route -q -n add -inet default 192.168.1.10 -ifscope en0",
	)
	mu.Lock()
	got := added["inet"]
	mu.Unlock()
	if got != (scopedDefault{"en0", "192.168.1.10"}) {
		t.Fatalf("added = %+v, want the verified route", got)
	}
}

func TestSyncScopedPreservesExistingRoute(t *testing.T) {
	cmds, done := stubScoped(t, en0Only("192.168.1.10"), func(family, iface string) ([]string, error) {
		return []string{"192.168.1.10"}, nil
	})
	defer done()

	if err := syncScoped("utun99"); err != nil {
		t.Fatal(err)
	}
	Down(Options{Name: "utun99"}, true)
	for _, cmd := range *cmds {
		if strings.HasPrefix(cmd, "route ") {
			t.Fatalf("changed a pre-existing route: %s", cmd)
		}
	}
}

func TestSyncScopedFollowsInterfaceSwitch(t *testing.T) {
	// Wi-Fi <-> Ethernet: the old interface's route goes, the new one's
	// is added. (syncScoped returns after recording, so the delete of the
	// old route shows up before the new add.)
	up := func(family, exclude string) (string, string, error) {
		if family == "inet6" {
			return "", "", errors.New("no inet6 default route")
		}
		return "en1", "10.0.0.1", nil
	}
	cmds, done := stubScoped(t, up, func(family, iface string) ([]string, error) {
		return nil, nil
	})
	defer done()
	mu.Lock()
	added["inet"] = scopedDefault{"en0", "192.168.1.10"}
	mu.Unlock()

	if err := syncScoped("utun99"); err != nil {
		t.Fatal(err)
	}
	wantCmds(t, cmds,
		"route -q -n delete -inet default 192.168.1.10 -ifscope en0",
		"route -q -n add -inet default 10.0.0.1 -ifscope en1",
	)
}

func TestSyncScopedKeepsIP6Uplink(t *testing.T) {
	up := func(family, exclude string) (string, string, error) {
		switch family {
		case "inet":
			return "en0", "192.168.1.10", nil
		case "inet6":
			return "en0", "fe80::1%en0", nil
		}
		return "", "", errors.New("no " + family + " default route")
	}
	scoped := func(family, iface string) ([]string, error) {
		if family == "inet6" {
			return []string{"fe80::1%en0"}, nil
		}
		return nil, nil
	}
	cmds, done := stubScoped(t, up, scoped)
	defer done()

	if err := syncScoped("utun99"); err != nil {
		t.Fatal(err)
	}
	wantCmds(t, cmds, "route -q -n add -inet default 192.168.1.10 -ifscope en0")
}

func TestRemoveStaleScopedLeavesMatchingRoute(t *testing.T) {
	cmds, done := stubScoped(t, en0Only("192.168.1.10"), func(family, iface string) ([]string, error) {
		return []string{"192.168.1.1", "192.168.1.10"}, nil
	})
	defer done()

	removeStaleScoped()
	wantCmds(t, cmds, "route -q -n delete -inet default 192.168.1.1 -ifscope en0")
}

func TestSyncScopedConcurrentAdd(t *testing.T) {
	for _, tc := range []struct {
		name string
		have []string
		fail bool
	}{
		{"matching", []string{"192.168.1.10"}, false},
		{"wrong gateway", []string{"192.168.1.1"}, true},
		{"missing", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			_, done := stubScoped(t, en0Only("192.168.1.10"), func(family, iface string) ([]string, error) {
				reads++
				if reads == 1 {
					return nil, nil
				}
				return tc.have, nil
			})
			defer done()
			runTool = func(stdin, name string, args ...string) (string, error) {
				return "", errors.New("route: writing to routing socket: File exists")
			}
			if err := syncScoped("utun99"); (err != nil) != tc.fail || reads != 2 {
				t.Fatalf("reads=%d err=%v", reads, err)
			}
			if _, ok := added["inet"]; ok {
				t.Fatal("claimed a route added by another process")
			}
		})
	}
}

func TestSyncScopedFailsLoudlyWhenNetstatFails(t *testing.T) {
	// An unread route table must not become a made-up "nothing scoped":
	// that's the silent path that kept crash leftovers invisible. Sync
	// errors, nothing is recorded, the next one retries.
	cmds, done := stubScoped(t, en0Only("192.168.1.10"), func(family, iface string) ([]string, error) {
		return nil, errors.New("netstat: sysctl failed")
	})
	defer done()

	err := syncScoped("utun99")
	if err == nil || !strings.Contains(err.Error(), "scoped to en0") {
		t.Fatalf("err = %v, want the netstat failure", err)
	}
	wantCmds(t, cmds)
	mu.Lock()
	_, recorded := added["inet"]
	mu.Unlock()
	if recorded {
		t.Fatal("nothing may be recorded from a failed verification")
	}
}

func TestPrepareProbeCleansUpTemporaryRoute(t *testing.T) {
	cmds, done := stubScoped(t, en0Only("192.168.1.1"), func(string, string) ([]string, error) { return nil, nil })
	defer done()
	restore, err := PrepareProbe()
	if err != nil {
		t.Fatal(err)
	}
	restore()
	wantCmds(t, cmds,
		"route -q -n add -inet default 192.168.1.1 -ifscope en0",
		"route -q -n delete -inet default 192.168.1.1 -ifscope en0")
}

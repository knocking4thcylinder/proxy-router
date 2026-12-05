//go:build darwin

package tun

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

// stubEscape points uplink/runTool at canned answers and records the route
// commands so the tests can inspect syncEscape/dropEscape without touching
// the system.
func stubEscape(t *testing.T, iface, gw string) (*[]string, func()) {
	t.Helper()
	oldUp, oldRun := uplink, runTool
	uplink = func(family, exclude string) (string, string, error) {
		if family != "inet" {
			return "", "", errors.New("no inet uplink")
		}
		return iface, gw, nil
	}
	cmds := []string{}
	runTool = func(stdin, name string, args ...string) (string, error) {
		cmds = append(cmds, strings.Join(append([]string{name}, args...), " "))
		return "", nil
	}
	mu.Lock()
	saved := escaped
	escaped = map[string]escapeRoute{}
	mu.Unlock()
	return &cmds, func() {
		uplink, runTool = oldUp, oldRun
		mu.Lock()
		escaped = saved
		mu.Unlock()
	}
}

func escapeRouteCmds(t *testing.T, o Options) []string {
	cmds, done := stubEscape(t, "en0", "192.168.1.1")
	defer done()
	if err := syncEscape(o); err != nil {
		t.Fatal(err)
	}
	return *cmds
}

func TestSyncEscapeUsesGatewayOnEthernet(t *testing.T) {
	cmds := escapeRouteCmds(t, Options{Name: "utun99", Escape: []netip.Prefix{mustPrefix("198.41.192.0/24")}})
	want := "route -q -n add -inet -net 198.41.192.0/24 192.168.1.1 -ifscope en0"
	if got := strings.Join(cmds, "\n"); got != want {
		t.Fatalf("escape route:\n%s\nwant:\n%s", got, want)
	}
}

func TestSyncEscapeUsesInterfaceRouteOnTunnel(t *testing.T) {
	cmds, done := stubEscape(t, "utun8", "")
	defer done()
	if err := syncEscape(Options{Name: "utun99", Escape: []netip.Prefix{mustPrefix("198.41.192.0/24")}}); err != nil {
		t.Fatal(err)
	}
	want := "route -q -n add -inet -net 198.41.192.0/24 -interface utun8"
	if got := strings.Join(*cmds, "\n"); got != want {
		t.Fatalf("escape route:\n%s\nwant:\n%s", got, want)
	}
}

func TestSyncEscapeRemovesStaleRoutes(t *testing.T) {
	cmds, done := stubEscape(t, "en0", "192.168.1.1")
	defer done()
	mu.Lock()
	escaped["8.8.8.8/32"] = escapeRoute{iface: "en0", gw: "192.168.1.1"}
	mu.Unlock()

	if err := syncEscape(Options{Name: "utun99", Escape: []netip.Prefix{mustPrefix("198.41.192.0/24")}}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(*cmds, "\n")
	if !strings.Contains(got, "route -q -n delete -inet -host 8.8.8.8 192.168.1.1 -ifscope en0") {
		t.Fatalf("expected the stale escape route to be deleted, got:\n%s", got)
	}
}

func TestDropEscapeRetriesFailedRemoval(t *testing.T) {
	cmds, done := stubEscape(t, "en0", "192.168.1.1")
	defer done()
	mu.Lock()
	escaped["8.8.8.8/32"] = escapeRoute{iface: "en0", gw: "192.168.1.1"}
	mu.Unlock()

	failures := 0
	oldRun := runTool
	runTool = func(stdin, name string, args ...string) (string, error) {
		*cmds = append(*cmds, strings.Join(append([]string{name}, args...), " "))
		failures++
		return "", errors.New("route: not found")
	}
	defer func() { runTool = oldRun }()

	dropEscape()
	mu.Lock()
	_, kept := escaped["8.8.8.8/32"]
	mu.Unlock()
	if !kept {
		t.Fatalf("dropEscape dropped the entry although removal failed")
	}
	if failures != 1 {
		t.Fatalf("expected one removal attempt, got %d", failures)
	}
	if len(*cmds) == 0 || !strings.Contains((*cmds)[0], "8.8.8.8") {
		t.Fatalf("expected a delete attempt for 8.8.8.8, got: %v", *cmds)
	}
}

func mustPrefix(s string) netip.Prefix {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		panic(err)
	}
	return p
}

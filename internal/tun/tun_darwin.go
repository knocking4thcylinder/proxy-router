package tun

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/knocking4thcylinder/proxy-router/internal/netif"
)

// FreeName returns an unused utunN name (macOS only accepts that form).
func FreeName() (string, error) {
	for n := 99; n < 256; n++ {
		name := fmt.Sprintf("utun%d", n)
		if _, err := net.InterfaceByName(name); err != nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("no free utun interface number")
}

// SocketMark is 0: macOS has no socket marks, the kill switch goes by user.
func SocketMark() int { return 0 }

func netstat(family string) string {
	out, _ := output("netstat", "-rn", "-f", family)
	return out
}

// checkRoutes refuses to touch split routes someone else owns: replacing
// them would break that VPN, and deleting them later would too.
func checkRoutes(rs []route, name string) error {
	var conflicts []string
	tables := map[string]string{}
	for _, r := range rs {
		if _, ok := tables[r.family]; !ok {
			tables[r.family] = netstat(r.family)
		}
		if present, ours, desc := splitRoute(tables[r.family], r, name); present && !ours {
			conflicts = append(conflicts, desc)
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("another VPN's routes are in the way (%s); disconnect it first: proxy-router doesn't replace routes it doesn't own", strings.Join(conflicts, ", "))
	}
	return nil
}

// Up points the split routes at the interface (IPv6 at a reject route
// unless o.IPv6), turns on the kill switch, and points system DNS into the
// TUN. It's safe to run again with changed options. On error, Down undoes
// what was done.
func Up(o Options) error {
	if err := ValidName(o.Name); err != nil {
		return err
	}
	// Kill switch first, so nothing leaks while the rest is set up.
	macOSNoLeak := o.KillSwitch || o.Name != ""
	// The TUN capture's macOS anchor is what exempts Tailscale's MagicDNS
	// (100.64/10 + 100.100.100.100) and their own transport from the plain
	// DNS block; running the TUN without it reinstates the "DNS doesn't
	// work" canary and leaks egress. Install it on every TUN up, remove it
	// only when the TUN fully stops (not on service-restart keep).
	if macOSNoLeak {
		if err := installKillSwitch(o); err != nil {
			return err
		}
	} else if err := clearKillSwitch(); err != nil {
		warn("can't remove the kill switch: %v", err)
	} // Escape routes: more specific than the split routes below, so the
	// proxy server's addresses (and the other escaped destinations) never
	// loop back into the TUN the service is capturing into. On macOS the
	// service's own xray outbounds aren't interface-bound (the physical
	// interface binding is a Linux/mark mechanism), so without these the
	// vless/security transport dials to the server are captured by the
	// very tunnel they are meant to serve.
	if err := syncEscape(o); err != nil {
		return err
	}
	if err := syncScoped(o.Name); err != nil {
		return err
	}
	rs := routes(o.IPv6)
	if err := checkRoutes(rs, o.Name); err != nil {
		return err
	}
	for _, r := range rs {
		// Ours from before: a crashed run's reject route, or the other
		// kind after tun.ipv6 changed. "add" fails while it's there.
		if present, ours, _ := splitRoute(netstat(r.family), r, o.Name); present && ours {
			_ = run("route", bsdDeleteArgs(r)...)
		}
		if err := run("route", bsdRouteArgs(r, o.Name)...); err != nil {
			if r.family == "inet6" && !hasIPv6(o.Name) {
				warn("IPv6 is unavailable, so there's none to capture (%v)", err)
				continue
			}
			return err
		}
	}
	if err := syncDNS(); err != nil {
		warn("can't point DNS at the TUN: %v", err)
	}
	return nil
}

// Down removes the routes and DNS settings, and the kill switch unless
// keepKillSwitch: the service keeps it while it restarts.
func Down(o Options, keepKillSwitch bool) {
	restoreDNS()
	dropEscape()
	for _, r := range routes(o.IPv6) {
		if present, ours, _ := splitRoute(netstat(r.family), r, o.Name); present && ours {
			_ = run("route", bsdDeleteArgs(r)...)
		}
	}
	mu.Lock()
	for family, s := range added {
		s.remove(family)
		delete(added, family)
	}
	mu.Unlock()
	if !keepKillSwitch {
		if err := clearKillSwitch(); err != nil {
			warn("can't remove the kill switch: %v", err)
		}
	}
}

// Cleanup removes everything Up leaves behind after the process is gone:
// the kill switch, the DNS override, the IPv6 reject routes and scoped
// defaults a crashed run left stale. (Routes into the TUN disappear with
// the interface.)
func Cleanup() error {
	restoreDNS()
	dropEscape()
	for _, r := range routes(false) {
		if present, ours, _ := splitRoute(netstat(r.family), r, ""); present && ours {
			_ = run("route", bsdDeleteArgs(r)...)
		}
	}
	removeStaleScoped()
	return clearKillSwitch()
}

// removeStaleScoped deletes scoped defaults on the uplink whose gateway
// doesn't match it: crashed-run leftovers that break every socket bound to
// the interface. One that matches stays: it is indistinguishable from
// another VPN's, and routes bound sockets exactly like the system-wide
// default anyway.
func removeStaleScoped() {
	for _, family := range []string{"inet", "inet6"} {
		iface, gw, err := uplink(family, "")
		if err != nil {
			continue // no uplink: nothing is scoped to it anyway
		}
		have, err := scopedDefaults(family, iface)
		if err != nil {
			warn("can't check the routes scoped to %s: %v", iface, err)
			continue
		}
		for _, other := range have {
			if other != gw {
				_ = run("route", scopedDefault{iface, other}.args("delete", family)...)
			}
		}
	}
}

// scopedDefault is a default route that only applies to sockets bound to
// iface.
//
// proxy-router binds its own sockets to the physical interface
// (IP_BOUND_IF) so they bypass the TUN, but macOS only honours that binding
// through a route scoped to the interface. It creates those for secondary
// interfaces only: the primary one (usually en0) has just the system-wide
// default route, which the TUN's split routes override, and bound sockets
// get "network is unreachable". So Up adds the scoped route itself.
type scopedDefault struct{ iface, gateway string }

func (s scopedDefault) args(op, family string) []string {
	return []string{"-q", "-n", op, "-" + family, "default", s.gateway, "-ifscope", s.iface}
}

func (s scopedDefault) remove(family string) {
	_ = run("route", s.args("delete", family)...)
}

// escapeRoute is one installed escape route: the interface it was added on
// and the gateway (empty for point-to-point tunnels, where "-interface"
// carries the route).
type escapeRoute struct {
	iface, gw string
}

// syncEscape installs the escape routes (more specific than the TUN's
// 0/1+128/0 capture routes) on the physical uplink: the proxy server's
// own addresses and the resolvers/direct ranges the capture would
// otherwise blackhole when the tunnel's transport can't complete.
// Idempotent and safe to re-run on Sync (network change): routes that are
// no longer wanted (a server left the subscription, a rule's IP changed)
// are removed, and removal failures are retried next time.
func physicalUplink(o Options) (iface, gw string) {
	if out, err := output("netstat", "-rn", "-f", "inet"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) >= 4 && f[0] == "default" {
				last := f[len(f)-1]
				if strings.HasPrefix(last, "utun") {
					continue
				}
				if ri, e := net.InterfaceByName(last); e == nil && ri.Flags&net.FlagUp != 0 {
					return last, ""
				}
			}
		}
	}
	if i, g, err := uplink("inet", o.Name); err == nil && !strings.HasPrefix(i, "utun") {
		return i, g
	}
	return "en0", ""
}

func tailscaleExitActive() bool {
	out, err := output("tailscale", "status", "--json")
	if err != nil {
		return false
	}
	return strings.Contains(out, `"ExitNode":`) && !strings.Contains(out, `"ExitNode":""`) && !strings.Contains(out, `"ExitNode":null`)
}

func utun8HasIPv4() bool {
	out, err := output("ifconfig", "utun8")
	return err == nil && strings.Contains(out, "inet 100.")
}

func syncEscape(o Options) error {
	var err error
	var cands []string
	// The exit-node tunnel (tailscale utun8) is the only route that reaches
	// filtered reality-server endpoints from some ISPs, so prefer it whenever
	// it carries a default route. Then the detected uplink, then the usual
	// physical names.
	if out, err := output("netstat", "-rn", "-f", "inet"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) >= 4 && f[0] == "default" && strings.HasPrefix(f[len(f)-1], "utun") {
				cands = append(cands, f[len(f)-1], "utun8")
				break
			}
		}
	}
	iface, gw, err := uplink("inet", o.Name)
	if err == nil && iface != "" {
		cands = append(cands, iface)
	}
	cands = append(cands, "en0", "en1", "utun8")
	var chosen, chosenGW string
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c] || c == o.Name {
			continue
		}
		seen[c] = true
		if ri, e := net.InterfaceByName(c); e == nil && ri.Flags&net.FlagUp != 0 {
			chosen = c
			if c == iface {
				chosenGW = gw
			}
			break
		}
	}
	if chosen == "" {
		return fmt.Errorf("can't find the physical uplink for escape routes: %w", err)
	}
	desired := map[string]netip.Prefix{}
	for _, p := range o.Escape {
		if p.IsValid() && !p.Addr().IsLoopback() && !p.Addr().IsLinkLocalUnicast() {
			desired[p.String()] = p
		}
	}
	mu.Lock()
	defer mu.Unlock()
	// Remove what this run installed but no longer wants (or on a different
	// interface), so subscription, rule or network changes don't leave
	// stale routes behind.
	for key, old := range escaped {
		p, ok := desired[key]
		if ok && old.iface == chosen && (ptp(chosen) || old.gw == chosenGW || chosenGW == "") {
			continue
		}
		if !ok {
			p, _ = netip.ParsePrefix(key)
		}
		if p.IsValid() {
			_ = run("route", escapeDel(p, old.iface, old.gw)...)
		}
		delete(escaped, key)
	}
	// Prior runs (crashes, stops that skipped dropEscape, launchd restarts)
	// leave stale host/net escapes on the uplink or utun8; new in-process state
	// starts empty so it would "exists"-skip and the stale utun8 dead-link
	// escape stays in the table. Rip any route for a desired prefix first so
	// the correct (exit-aware) one is always installed fresh.
	for _, p := range desired {
		_ = run("route", routeDelAny(p)...)
	}

	for _, p := range desired {
		if _, there := escaped[p.String()]; there {
			continue
		}
		routeIface, routeGW := chosen, chosenGW
		if !isTailnet(p.Addr()) && !strings.HasPrefix(chosen, "utun") {
			if phys, pgw, err := uplink("inet", o.Name); err == nil && !strings.HasPrefix(phys, "utun") && phys != "" {
				routeIface, routeGW = phys, pgw
			} else if ph, _ := physicalUplink(o); ph != "" && ph != o.Name {
				routeIface, routeGW = ph, ""
			}
		}
		// utun8 is only a carrier when it holds a 100.x Tailscale address (exit
		// node / magic dns); without it the point-to-point link dead-ends the
		// daemon's own server dial (000 loop). Tailnet ranges ride utun8 either
		// way; public literals fall back to the uplink when utun8 is bare.
		if strings.HasPrefix(chosen, "utun") && !isTailnet(p.Addr()) && !(utun8HasIPv4() && tailscaleExitActive()) {
			if !strings.HasPrefix(routeIface, "utun") {
				// already physical
			} else if phys, _, err := uplink("inet", o.Name); err == nil && phys != "" && !strings.HasPrefix(phys, "utun") {
				routeIface, routeGW = phys, ""
			} else {
				routeIface = "en0"
			}
		}
		args := escapeAdd(p, routeIface, routeGW)
		if rerr := run("route", args...); rerr != nil {
			if !strings.Contains(rerr.Error(), "exists") {
				warn("escape route %s via %s: %v", p, chosen, rerr)
				continue
			}
		}
		escaped[p.String()] = escapeRoute{iface: chosen, gw: chosenGW}
	}
	return nil
}

// escapeAdd builds the route command that installs p on iface. Tunnels
// (utun) are point-to-point: "-interface iface" carries the route. Ethernet
// and Wi-Fi are not: an interface-only host route to an off-link address has
// no next hop and forwards nothing, so the uplink's gateway is used with
// "-ifscope iface" instead.
func escapeAdd(p netip.Prefix, iface, gw string) []string {
	return escapeRouteCmd("add", p, iface, gw)
}

func escapeDel(p netip.Prefix, iface, gw string) []string {
	return escapeRouteCmd("delete", p, iface, gw)
}

func escapeRouteCmd(op string, p netip.Prefix, iface, gw string) []string {
	family := "inet"
	pfx := p.Addr().String()
	if p.Addr().Is6() {
		family = "inet6"
	}
	arg := "-host"
	netForm := p.Bits() < p.Addr().BitLen()
	if netForm {
		arg = "-net"
	}
	base := []string{"-q", "-n", op, "-" + family, arg, pfx}
	// point-to-point tunnels: a host (/32) route is carried by "-gateway
	// iface" (the utun8 peer link); "-interface" only carries the net-form
	// records the capture set uses (0/1, 128/0). Gateway form is what made
	// utun8 carry the reality-server /32 in the only window where the daemon
	// transport opened (yt=200).
	if gw == "" && ptp(iface) {
		if netForm {
			return append(base, "-interface", iface)
		}
		return append(base, "-gateway", iface)
	}
	if gw == "" {
		return append(base, "-interface", iface)
	}
	return append(base, gw, "-ifscope", iface)
}

// isTailnet reports prefixes the Tailscale exit tunnel (utun8) actually
// delivers: its resolver + carrier ranges. Anything else egressing through
// utun8 hits a point-to-point link with no exit node, so the socket stalls
// (the vless reality dial loop). Those prefixes must escape through the
// physical uplink instead.
func isTailnet(a netip.Addr) bool {
	if a.Is4() {
		ip := a.As4()
		if ip[0] == 100 && (ip[1]&0xc0) == 0x40 { // 100.64.0.0/10
			return true
		}
		return ip[0] == 100 && ip[1] == 100 && ip[2] == 100 && ip[3] == 100
	}
	return strings.HasPrefix(a.String(), "fd7a:115c:a1e0:")
}

// ptp reports whether iface is a point-to-point tunnel interface, where
// "-interface iface" routes forward and a gateway is not needed.
func ptp(iface string) bool {
	return strings.HasPrefix(iface, "utun")
}

// dropEscape removes escape routes this run installed. Entries whose
// removal fails are kept, so a later Sync/stop can retry instead of
// forgetting them.
func routeDelAny(p netip.Prefix) []string {
	family := "inet"
	arg := "-host"
	if p.Addr().Is6() {
		family = "inet6"
	}
	if p.Bits() < p.Addr().BitLen() {
		arg = "-net"
	}
	if p.Addr().Is6() {
		return []string{"-nq", "delete", "-" + family, arg, p.Addr().String()}
	}
	return []string{"-nq", "delete", "-" + family, arg, p.Addr().String()}
}

func dropEscape() {
	mu.Lock()
	defer mu.Unlock()
	for key, old := range escaped {
		p, err := netip.ParsePrefix(key)
		if err != nil {
			delete(escaped, key)
			continue
		}
		if err := run("route", escapeDel(p, old.iface, old.gw)...); err == nil {
			delete(escaped, key)
		}
	}
}

var (
	mu      sync.Mutex
	added   = map[string]scopedDefault{} // family -> route Up added
	escaped = map[string]escapeRoute{}   // prefix -> escape route this run installed
)

// Uplink and scopedDefaults are the netif lookups syncScoped verifies with;
// tests replace them.
var (
	uplink         = netif.Uplink
	scopedDefaults = netif.ScopedDefaults
)

// Sync follows network changes (Wi-Fi <-> Ethernet, new gateway, DHCP
// rewriting DNS): it keeps a scoped default route on the physical
// interface, DNS pointed into the TUN, and the escape routes in place.
// Run it whenever the network may have changed, and now and then.
func Sync(o Options) error {
	if err := syncEscape(o); err != nil {
		return err
	}
	if err := syncScoped(o.Name); err != nil {
		return err
	}
	return syncDNS()
}

// syncScoped keeps a default route scoped to the physical interface, for
// IPv6 too: its split routes are always there, into the TUN or rejected.
//
// The route table decides, not memory: macOS drops the route on sleep/wake
// or interface teardown while the gateway stays put, and a crashed run
// leaves one behind with an old gateway. So every call checks what's really
// scoped to the uplink, replaces what doesn't match its current gateway,
// and trusts what it verified. A mismatched scoped route on the primary
// interface can only be a leftover — macOS scopes secondary interfaces'
// own routes, never the primary one's — and it breaks every bound socket
// until it's gone. A matching one is adopted and removed at Down: it's
// either a crashed run's leftover with an unchanged gateway, or another
// VPN's — indistinguishable, but routed identically to the system-wide
// default, so deleting it changes nothing. (Cleanup, with no run to take
// over for, leaves matching routes alone; see removeStaleScoped.)
func syncScoped(name string) error {
	mu.Lock()
	defer mu.Unlock()
	for _, family := range []string{"inet", "inet6"} {
		iface, gw, err := uplink(family, name)
		if err != nil {
			if family == "inet6" {
				continue // no IPv6 uplink: nothing to bypass
			}
			return err
		}
		want := scopedDefault{iface, gw}
		// A different interface than last time (Wi-Fi <-> Ethernet): take
		// ours off it.
		if old, ok := added[family]; ok && old.iface != iface {
			old.remove(family)
			delete(added, family)
		}
		stale, err := scopedDefaults(family, iface)
		if err != nil {
			if family == "inet6" {
				continue // no IPv6 answer; try again next Sync
			}
			// An unread table must not become a made-up "nothing scoped":
			// with a crash leftover sitting there, the add below would
			// fail File exists, be swallowed, and record a route that was
			// never verified.
			return fmt.Errorf("can't read the routes scoped to %s: %w", iface, err)
		}
		if !slices.Contains(stale, gw) {
			for _, other := range stale {
				_ = run("route", scopedDefault{iface, other}.args("delete", family)...)
			}
			switch err := run("route", want.args("add", family)...); {
			case err == nil:
			case strings.Contains(err.Error(), "File exists"):
				// Added between the netstat and now (or netstat failed);
				// the next Sync verifies it.
			default:
				return fmt.Errorf("can't add a default route scoped to %s: %w", iface, err)
			}
		}
		added[family] = want
	}
	return nil
}

func primaryService() string {
	out, _ := scutil("show State:/Network/Global/IPv4\n")
	d, _ := parseScutil(out)
	if p := d["PrimaryService"]; len(p) == 1 && serviceID.MatchString(p[0]) {
		return p[0]
	}
	return ""
}

func readBackup() (dnsBackup, bool) {
	out, _ := scutil("show " + dnsBackupKey + "\n")
	return parseBackup(out)
}

func syncDNS() error {
	return errors.Join(syncPrimaryDNS(), syncSupplementalDNS())
}

// syncPrimaryDNS points the primary service's DNS at DNSServer, following changes
// of the primary service, and saves what it replaces.
func syncPrimaryDNS() error {
	primary := primaryService()
	b, saved := readBackup()
	if saved && b.Service != primary {
		if _, err := scutil(restoreDNSScript(b)); err != nil {
			return err
		}
	}
	if primary == "" {
		return nil
	}
	out, _ := scutil("show " + setupDNSKey(primary) + "\n")
	cur, hadKey := parseScutil(out)
	if slices.Equal(cur["ServerAddresses"], []string{DNSServer}) {
		return nil
	}
	// Save what's there now: it's newer than an older backup if the
	// settings were re-applied (the user changed them).
	if _, err := scutil(backupScript(dnsBackup{Service: primary, HadKey: hadKey, Servers: cur["ServerAddresses"]})); err != nil {
		return err
	}
	_, err := scutil(applyDNSScript(primary))
	return err
}

func restoreDNS() {
	if out, err := scutil("remove " + tunDNSKey + "\n"); err != nil {
		warn("can't remove the TUN resolver: %v", err)
	} else if msg := strings.TrimSpace(out); msg != "" && !strings.Contains(msg, "No such key") {
		warn("can't remove the TUN resolver: %s", msg)
	}
	if b, ok := readBackup(); ok {
		if _, err := scutil(restoreDNSScript(b)); err != nil {
			warn("can't restore DNS settings: %v", err)
		}
	}

}

func installKillSwitch(o Options) error {
	// pf is off by default; enabling it with only macOS's own rules
	// changes nothing, so it's left on afterwards.
	if out, err := output("pfctl", "-s", "info"); err == nil && !strings.Contains(out, "Status: Enabled") {
		if err := run("pfctl", "-E"); err != nil {
			return err
		}
	}
	// pf on macOS takes the rules better from a file; piping them on stdin
	// under launchd gets the pfctl killed and silently leaves the old
	// anchor content in place. Write a temp file and load that.
	pfTemp := filepath.Join(os.TempDir(), "proxy-router-pf.rules")
	if err := os.WriteFile(pfTemp, []byte(pfRules(o)), 0600); err != nil {
		return err
	}
	defer os.Remove(pfTemp)
	err := run("pfctl", "-a", pfAnchor, "-f", pfTemp)
	return err
}

// ClearKillSwitch removes the macOS kill-switch anchor. The launchd/root
// "stop --system" path ends here: leaving the anchor up is the
// "service shows stopped but the network is still dead" state.
func EnsureKillSwitch(o Options) error {
	return installKillSwitch(o)
}

func ClearKillSwitch() error {
	return clearKillSwitch()
}

func clearKillSwitch() error {
	return run("pfctl", "-a", pfAnchor, "-F", "all")
}

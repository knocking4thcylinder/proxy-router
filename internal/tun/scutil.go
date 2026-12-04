package tun

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// macOS DNS goes through the dynamic store (scutil). Up overrides the DNS
// servers of the primary network service with Setup:/Network/Service/<id>/DNS,
// which takes precedence over what DHCP puts in State:, and isn't written to
// disk: a reboot reverts it. What it replaced is saved under dnsBackupKey,
// also in the dynamic store, so even a later process (after a crash) can
// put it back.

const dnsBackupKey = "State:/Network/io.github.knocking4thcylinder.proxy-router/DNS"

// This DNS-only service is ours. Unlike the primary service, it can compete
// with VPNs that register their own supplemental default resolver.
const tunDNSKey = "State:/Network/Service/io.github.knocking4thcylinder.proxy-router/DNS"

func scutil(script string) (string, error) {
	return runTool(script, "scutil")
}

// An empty match domain is a catch-all. configd strips SearchOrder from
// DNS-only services, but honors a numeric order paired with each match
// domain. More specific zones (including MagicDNS) still win first.
const tunDNSScript = "d.init\n" +
	"d.add ServerAddresses * " + DNSServer + "\n" +
	"d.add SupplementalMatchDomains * \"\"\n" +
	"d.add SupplementalMatchOrders * # 1\n" +
	"set " + tunDNSKey + "\n"

func syncSupplementalDNS() error {
	out, err := scutil("show " + tunDNSKey + "\n")
	if err != nil {
		return err
	}
	d, _ := parseScutil(out)
	if slices.Equal(d["ServerAddresses"], []string{DNSServer}) &&
		slices.Equal(d["SupplementalMatchDomains"], []string{""}) &&
		slices.Equal(d["SupplementalMatchOrders"], []string{"1"}) {
		return nil
	}
	out, err = scutil(tunDNSScript)
	if err == nil && strings.TrimSpace(out) != "" {
		// Interactive scutil commands can report a failure with exit code 0.
		return fmt.Errorf("setting TUN resolver: %s", strings.TrimSpace(out))
	}
	return err
}

// resolverBackups remembers the ServerAddresses every other service
// resolver had before Up pointed them at DNSServer while the TUN is up
// (the Tailscale MagicDNS 100.100.100.100 entry among them). Their
// queries get captured into the TUN otherwise, where nothing answers -
// the "DNS doesn't work" warning. restoreDNS puts the originals back.
var resolverBackups = map[string][]string{}

// tailscaleResolvers are the MagicDNS service addresses the wipe must not
// replace: leaving Tailscale's own resolver entry intact is what keeps the
// Tailscale app's DNS health check quiet while the TUN is up.
var tailscaleResolvers = []string{"100.100.100.100", "fd7a:115c:a1e0::53"}

func isTailscaleResolver(addrs []string) bool {
	for _, a := range addrs {
		found := false
		for _, t := range tailscaleResolvers {
			if a == t {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(addrs) > 0
}

func serviceDNSKeys() ([]string, error) {
	out, err := scutil("list\n")
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, line := range strings.Split(out, "\n") {
		k := strings.TrimSpace(line)
		if !strings.HasSuffix(k, "/DNS") || k == tunDNSKey || k == dnsBackupKey {
			continue
		}
		if !strings.HasPrefix(k, "State:/Network/Service/") && !strings.HasPrefix(k, "Setup:/Network/Service/") {
			continue
		}
		keys = append(keys, k)
	}
	return keys, nil
}

func isTUNResolver(addrs []string) bool {
	return slices.Equal(cleanAddrs(addrs), []string{DNSServer})
}

func setResolverScript(key, id string) string {
	// get first: keep the rest of the dictionary (search domains, match
	// domains, search order) intact, so restoring them later doesn't lose
	// anything orderly teardown couldn't reconstruct.
	return fmt.Sprintf("d.init\nget %s\nd.add Service %s\nd.add ServerAddresses * %s\nset %s\n", key, id, DNSServer, key)
}

func syncServiceResolvers() error {
	keys, err := serviceDNSKeys()
	if err != nil {
		return err
	}
	var script string
	for _, key := range keys {
		out, err := scutil("show " + key + "\n")
		if err != nil {
			continue
		}
		d, _ := parseScutil(out)
		addrs := cleanAddrs(d["ServerAddresses"])
		if len(addrs) == 0 || slices.Equal(addrs, []string{DNSServer}) {
			continue
		}
		if isTailscaleResolver(addrs) {
			// Tailscale's own MagicDNS resolver stays the configured address;
			// its traffic is kept out of the TUN by the escape routes instead.
			continue
		}
		if _, ok := resolverBackups[key]; !ok {
			resolverBackups[key] = addrs
		}
		id := "proxy-router"
		if f := strings.Split(key, "/"); len(f) >= 4 {
			id = f[len(f)-2]
		}
		script += setResolverScript(key, id)
	}
	if script == "" {
		return nil
	}
	out, err := scutil(script)
	if err == nil && strings.TrimSpace(out) != "" {
		return fmt.Errorf("pointing service resolvers at the TUN: %s", strings.TrimSpace(out))
	}
	return err
}

func restoreServiceResolvers() {
	if len(resolverBackups) == 0 {
		return
	}
	var script string
	for key, addrs := range resolverBackups {
		if len(addrs) == 0 {
			script += "remove " + key + "\n"
			continue
		}
		id := "proxy-router"
		if f := strings.Split(key, "/"); len(f) >= 4 {
			id = f[len(f)-2]
		}
		script += fmt.Sprintf("d.init\nget %s\nd.add Service %s\nd.add ServerAddresses * %s\nset %s\n", key, id, strings.Join(addrs, " "), key)
	}
	clear(resolverBackups)
	if _, err := scutil(script); err != nil {
		warn("can't restore service resolvers: %v", err)
	}
}

var serviceID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func setupDNSKey(service string) string {
	return "Setup:/Network/Service/" + service + "/DNS"
}

// dnsBackup is what Up replaced.
type dnsBackup struct {
	Service string
	// HadKey is whether the service had a Setup DNS dictionary at all.
	HadKey bool
	// Servers are its ServerAddresses, if any.
	Servers []string
}

// parseScutil reads the top level of a dictionary printed by "scutil show":
// scalars become one-element slices, arrays keep their order. ok is false
// for "No such key".
func parseScutil(out string) (dict map[string][]string, ok bool) {
	if !strings.Contains(out, "<dictionary>") {
		return nil, false
	}
	dict = map[string][]string{}
	depth, key := 0, ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "}":
			depth--
			continue
		case strings.HasSuffix(line, "<dictionary> {") && depth == 0:
			depth = 1
			continue
		}
		// scutil prints an empty string as "0 : " inside an array.
		k, v, found := strings.Cut(line, " :")
		v = strings.TrimPrefix(v, " ")
		if !found {
			continue
		}
		if depth == 1 {
			key = k
			if strings.HasSuffix(v, "{") {
				depth++
				dict[key] = []string{}
			} else {
				dict[key] = []string{v}
			}
		} else if depth == 2 {
			if strings.HasSuffix(v, "{") {
				depth++
			} else {
				dict[key] = append(dict[key], v)
			}
		} else if strings.HasSuffix(v, "{") {
			depth++
		}
	}
	return dict, true
}

// cleanAddrs keeps the entries that are IP addresses, so nothing else can
// end up in a scutil script.
func cleanAddrs(in []string) []string {
	var out []string
	for _, s := range in {
		if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, a.String())
		}
	}
	return out
}

func parseBackup(out string) (dnsBackup, bool) {
	d, ok := parseScutil(out)
	if !ok || len(d["Service"]) != 1 || !serviceID.MatchString(d["Service"][0]) {
		return dnsBackup{}, false
	}
	return dnsBackup{
		Service: d["Service"][0],
		HadKey:  len(d["HadKey"]) == 1 && d["HadKey"][0] == "1",
		Servers: cleanAddrs(d["Servers"]),
	}, true
}

// backupScript saves b.
func backupScript(b dnsBackup) string {
	had := "0"
	if b.HadKey {
		had = "1"
	}
	s := fmt.Sprintf("d.init\nd.add Service %s\nd.add HadKey %s\n", b.Service, had)
	if servers := cleanAddrs(b.Servers); len(servers) > 0 {
		s += "d.add Servers * " + strings.Join(servers, " ") + "\n"
	}
	return s + "set " + dnsBackupKey + "\n"
}

// applyDNSScript points the service's DNS at DNSServer, keeping its other
// settings (search domains).
func applyDNSScript(service string) string {
	key := setupDNSKey(service)
	return fmt.Sprintf("d.init\nget %s\nd.add ServerAddresses * %s\nset %s\n", key, DNSServer, key)
}

// restoreDNSScript undoes applyDNSScript and drops the backup.
func restoreDNSScript(b dnsBackup) string {
	key := setupDNSKey(b.Service)
	var s string
	switch servers := cleanAddrs(b.Servers); {
	case !b.HadKey:
		s = "remove " + key + "\n"
	case len(servers) > 0:
		s = fmt.Sprintf("d.init\nget %s\nd.add ServerAddresses * %s\nset %s\n", key, strings.Join(servers, " "), key)
	default:
		s = fmt.Sprintf("d.init\nget %s\nd.remove ServerAddresses\nset %s\n", key, key)
	}
	return s + "remove " + dnsBackupKey + "\n"
}

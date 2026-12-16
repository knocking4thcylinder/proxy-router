package tun

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// macOS DNS goes through the dynamic store (scutil). Up overrides the DNS
// servers of the primary network service with Setup:/Network/Service/<id>/DNS,
// which takes precedence over what DHCP puts in State:, and isn't written to
// disk: a reboot reverts it. What it replaced is saved under dnsBackupKey,
// also in the dynamic store, so even a later process (after a crash) can
// put it back.

const dnsBackupKey = "State:/Network/io.github.knocking4thcylinder.proxy-router/DNS"

// This DNS-only service is ours. Unlike the primary service, it can compete
// with VPNs that register their own supplemental default resolver. When
// Tailscale owns that default, syncSupplementalDNSFor removes our entry so
// the two catch-alls never compete.
const tunDNSKey = "State:/Network/Service/io.github.knocking4thcylinder.proxy-router/DNS"

// Lower resolver orders win on macOS. Keep a proxy-router catch-all ahead of
// the ordinary network resolver while leaving Tailscale's global MagicDNS
// resolver (normally around 100000) in charge when it owns the default.
const tunDNSOrder = 150000
const tunDNSOrderText = "150000"

var dnsMu sync.Mutex

func scutil(script string) (string, error) {
	return runTool(script, "scutil")
}

// An empty match domain is a catch-all. configd strips SearchOrder from
// DNS-only services, but honors a numeric order paired with each match
// domain. More specific zones (including scoped MagicDNS) still win first.
const tunDNSScript = "d.init\n" +
	"d.add ServerAddresses * " + DNSServer + "\n" +
	"d.add SupplementalMatchDomains * \"\"\n" +
	"d.add SupplementalMatchOrders * # " + tunDNSOrderText + "\n" +
	"set " + tunDNSKey + "\n"

func syncSupplementalDNS() error {
	dnsMu.Lock()
	defer dnsMu.Unlock()
	resolvers, err := output("scutil", "--dns")
	if err != nil {
		return fmt.Errorf("checking macOS resolvers: %w", err)
	}
	_, global := magicDNSState(resolvers)
	return syncSupplementalDNSFor(global)
}

// syncSupplementalDNSFor keeps the TUN resolver out of the way when
// Tailscale owns the global/default resolver. Two competing catch-all
// supplemental resolvers cause configd to repeatedly re-rank DNS and make
// Tailscale report that its DNS configuration is being overridden.
func syncSupplementalDNSFor(tailscaleDefault bool) error {
	if tailscaleDefault {
		out, err := scutil("show " + tunDNSKey + "\n")
		if err != nil {
			return err
		}
		if strings.Contains(out, "No such key") || strings.TrimSpace(out) == "" {
			return nil
		}
		if _, ok := parseScutil(out); !ok {
			return fmt.Errorf("reading TUN resolver: unexpected scutil output: %s", strings.TrimSpace(out))
		}
		out, err = scutil("remove " + tunDNSKey + "\n")
		if err != nil {
			return err
		}
		if msg := strings.TrimSpace(out); msg != "" && !strings.Contains(msg, "No such key") {
			return fmt.Errorf("removing TUN resolver: %s", msg)
		}
		return nil
	}
	out, err := scutil("show " + tunDNSKey + "\n")
	if err != nil {
		return err
	}
	d, _ := parseScutil(out)
	if slices.Equal(d["ServerAddresses"], []string{DNSServer}) &&
		slices.Equal(d["SupplementalMatchDomains"], []string{""}) &&
		slices.Equal(d["SupplementalMatchOrders"], []string{tunDNSOrderText}) {
		return nil
	}
	out, err = scutil(tunDNSScript)
	if err == nil && strings.TrimSpace(out) != "" {
		// Interactive scutil commands can report a failure with exit code 0.
		return fmt.Errorf("setting TUN resolver: %s", strings.TrimSpace(out))
	}
	return err
}

// hasMagicDNS reports whether a Tailscale resolver is active.
func hasMagicDNS(resolvers string) bool {
	active, _ := magicDNSState(resolvers)
	return active
}

// magicDNSState reports whether a Tailscale resolver is active and whether it
// is the global/default resolver. A resolver with an explicit domain is
// scoped, so proxy-router's public catch-all can coexist with it. Tailscale's
// Network Extension may omit if_index; its Supplemental flag still identifies
// the resolver as a VPN-provided entry.
func magicDNSState(resolvers string) (active, global bool) {
	var magic, tunnel, scoped, catchall, supplemental bool
	flush := func() {
		if !magic || (!tunnel && !supplemental) {
			return
		}
		active = true
		if catchall || !scoped {
			global = true
		}
	}
	for _, line := range strings.Split(resolvers, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "DNS configuration (for scoped queries)") {
			break
		}
		key, value, _ := strings.Cut(line, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case strings.HasPrefix(key, "resolver #"):
			flush()
			magic, tunnel, scoped, catchall, supplemental = false, false, false, false, false
		case strings.HasPrefix(key, "nameserver["):
			if value == "100.100.100.100" || value == "fd7a:115c:a1e0::53" {
				magic = true
			}
		case key == "if_index":
			tunnel = strings.Contains(value, "(utun")
		case key == "domain":
			if value == "" || value == "." {
				catchall = true
			} else {
				scoped = true
			}
		case key == "flags":
			if strings.Contains(value, "Scoped") {
				scoped = true
			}
			supplemental = strings.Contains(value, "Supplemental")
		}
	}
	flush()
	return active, global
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

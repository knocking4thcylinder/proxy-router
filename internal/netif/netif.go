// Package netif detects when another VPN's tunnel owns the default route,
// so proxy-router can send its own connections around it.
//
// A VPN can own it with a default route of its own, or with split routes
// (0.0.0.0/1 + 128.0.0.0/1, ::/1 + 8000::/1) that beat the default route
// without replacing it. Both count, for IPv4 and IPv6.
package netif

import (
	"fmt"
	"strings"
)

// Route is a default route candidate.
type Route struct {
	Iface   string
	Gateway bool // has a real next-hop gateway (not a point-to-point link)
	// Addr is the next hop as printed by netstat (BSD only).
	Addr string
	// Scoped routes (macOS "I" flag) only apply to sockets bound to Iface.
	Scoped bool
}

// Detection is the result of inspecting default routes.
type Detection struct {
	// Tunnel is the VPN interface holding the default route, if any.
	Tunnel string
	// Physical is the interface to bind to so traffic bypasses Tunnel.
	Physical string
}

// isTunnel reports interface names used by VPN/TUN software.
func isTunnel(name string) bool {
	for _, p := range []string{"utun", "tun", "prtun", "tap", "wg", "ipsec", "ppp", "gif", "stf"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// isVirtual reports interfaces that are never a useful uplink.
func isVirtual(name string) bool {
	for _, p := range []string{"lo", "bridge", "awdl", "llw", "anpi", "ap", "docker", "veth", "virbr", "vmnet"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// pick decides from default routes ordered by priority (active first).
// Scoped routes don't count: they only apply to sockets bound to their
// interface, and macOS gives every utun one (iCloud Private Relay and
// Continuity's included), which comes first when there's no IPv6 uplink.
func pick(routes []Route) Detection {
	for _, r := range routes {
		if r.Scoped {
			continue
		}
		if isTunnel(r.Iface) {
			return Detection{Tunnel: r.Iface, Physical: physical(routes, "")}
		}
		break
	}
	return Detection{}
}

// physical returns the first real uplink among routes, skipping exclude.
func physical(routes []Route, exclude string) string {
	selected, _ := uplink(routes, exclude)
	return selected.Iface
}

// Physical returns the real uplink (e.g. en0) whether or not a VPN is in
// front of it. TUN mode binds to it so its own traffic can't loop.
func Physical(exclude string) (string, error) {
	routes, err := defaultRoutes()
	if err != nil {
		return "", err
	}
	if p := physical(routes, exclude); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("no physical network interface with a default route")
}

// uplink prefers the system-wide default. When another VPN owns it,
// interface-bound sockets can still use a scoped physical default.
func uplink(routes []Route, exclude string) (Route, bool) {
	var fallback Route
	for _, r := range routes {
		if !r.Gateway || r.Iface == exclude || isTunnel(r.Iface) || isVirtual(r.Iface) {
			continue
		}
		if !r.Scoped {
			return r, true
		}
		if fallback.Iface == "" {
			fallback = r
		}
	}
	return fallback, fallback.Iface != ""
}

// parseNetstat reads default routes from BSD `netstat -rn` output.
func parseNetstat(out string) []Route {
	var routes, split []Route
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		gateway, flags, iface := f[1], f[2], f[3]
		switch f[0] {
		case "default":
			// Darwin also prints "default" for a scoped host route to
			// 0.0.0.0 (UGHSbI). It cannot carry traffic to other hosts.
			if strings.ContainsAny(flags, "Hb") {
				continue
			}
			routes = append(routes, Route{
				Iface:   iface,
				Gateway: strings.Contains(flags, "G") && !strings.HasPrefix(gateway, "link#"),
				Addr:    gateway,
				Scoped:  strings.Contains(flags, "I"),
			})
		case "0/1", "128.0/1", "::/1", "8000::/1":
			// VPNs that use split routes (WireGuard, OpenVPN, our own TUN)
			// override the default route without replacing it.
			if isTunnel(iface) {
				split = append(split, Route{Iface: iface})
			}
		}
	}
	if len(split) > 0 {
		routes = append(split[:1], routes...)
	}
	return routes
}

// Detect inspects the system's default routes.
func Detect() (Detection, error) {
	routes, err := defaultRoutes()
	if err != nil {
		return Detection{}, err
	}
	d := pick(routes)
	if d.Tunnel == "" {
		// A VPN that only takes IPv6 over still captures traffic.
		r6, _ := familyRoutes("inet6")
		if t := pick(r6).Tunnel; t != "" {
			d = Detection{Tunnel: t, Physical: physical(routes, "")}
		}
	}
	return d, nil
}

// defaultRoutes lists IPv4 default route candidates, active first.
func defaultRoutes() ([]Route, error) {
	return familyRoutes("inet")
}

// Uplink returns the physical default for bound sockets, skipping exclude.
func Uplink(family, exclude string) (Route, error) {
	routes, err := familyRoutes(family)
	if err != nil {
		return Route{}, err
	}
	r, ok := uplink(routes, exclude)
	if !ok {
		return Route{}, fmt.Errorf("no %s default route", family)
	}
	return r, nil
}

// ScopedDefaults lists the gateways of the default routes scoped to iface
// (macOS "I" flag: they apply only to sockets bound to it). Bound sockets
// need one with the uplink's current gateway; anything else on the primary
// interface is a leftover.
func ScopedDefaults(family, iface string) ([]string, error) {
	routes, err := familyRoutes(family)
	if err != nil {
		return nil, err
	}
	return scopedDefaults(routes, iface), nil
}

// scopedDefaults picks those gateways from already-parsed netstat output.
func scopedDefaults(routes []Route, iface string) []string {
	var gateways []string
	for _, r := range routes {
		if r.Scoped && r.Iface == iface && r.Addr != "" {
			gateways = append(gateways, r.Addr)
		}
	}
	return gateways
}

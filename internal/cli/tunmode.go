package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"runtime"
	"strings"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/tun"
)

// serverEscapePrefixes keeps the proxy server's own addresses (plus the
// tunOptions is what TUN mode applies for e's config.
func tunEscapePrefixes(state *config.State, rules *config.Rules) []netip.Prefix {
	var escape []netip.Prefix
	seen := map[string]bool{}
	add := func(p netip.Prefix) {
		p = p.Masked()
		if seen[p.String()] {
			return
		}
		seen[p.String()] = true
		escape = append(escape, p)
	}
	if state != nil {
		for _, sub := range state.Subscriptions {
			for _, s := range sub.Servers {
				host := s.Address
				if h, _, err := net.SplitHostPort(host); err == nil {
					host = h
				}
				if a, err := netip.ParseAddr(host); err == nil {
					add(netip.PrefixFrom(a, a.BitLen()))
				}
			}
		}
	}
	if rules != nil {
		for _, r := range rules.Rules {
			if r.Outbound != "direct" {
				continue
			}
			for _, raw := range append([]string{}, r.IP...) {
				raw = strings.TrimSpace(raw)
				if strings.Contains(raw, ":") {
					continue
				}
				if p, err := netip.ParsePrefix(raw); err == nil {
					add(p)
				} else if a, err := netip.ParseAddr(raw); err == nil {
					add(netip.PrefixFrom(a, a.BitLen()))
				}
			}
		}
	}
	return escape
}

// jsonServerPrefixes walks the whole state JSON for any server/pool/vnext IP
// literal (host:port allowed) -- subscription addresses live under
// servers[i].pool/members[j]/settings/vnext[k]/address, deeper than the
// top-level Servers table the rules list above covers.
func jsonServerPrefixes(state *config.State) []netip.Prefix {
	var out []netip.Prefix
	if state == nil {
		return out
	}
	b, err := json.Marshal(state)
	if err != nil {
		return out
	}
	re := regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?::[0-9]+)?\b`)
	seen := map[string]bool{}
	for _, m := range re.FindAllString(string(b), -1) {
		host := m
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		a, err := netip.ParseAddr(host)
		if err != nil {
			continue
		}
		if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() {
			continue
		}
		p := netip.PrefixFrom(a, a.BitLen()).Masked()
		if seen[p.String()] {
			continue
		}
		seen[p.String()] = true
		out = append(out, p)
	}
	return out
}

func tunOptions(e *env, rules *config.Rules, name string) tun.Options {
	t := e.cfg.TUN
	o := tun.NewOptions(name, t.IPv6, t.KillSwitch, e.cfg.SystemRoute)
	o.Escape = append(o.Escape, tunEscapePrefixes(e.state, rules)...)
	o.Escape = append(o.Escape, jsonServerPrefixes(e.state)...)
	return o
}

// clearTUN removes what TUN mode leaves in place when the service stops
// (the kill switch) or crashes. It's how "proxy-router stop" always gets
// the network back. Needs root; a TUN run in the foreground keeps its own.
func clearTUN() {
	if runtime.GOOS == "darwin" {
		// macOS stops through launchd too (stop --system, daemon kill);
		// the kill-switch pf anchor must not survive any of them.
		_ = tun.ClearKillSwitch()
	}
	if os.Geteuid() != 0 {
		return
	}
	if dir, err := configDir(); err == nil {
		if st, ok := readRunStatus(dir); ok && !st.Service && st.Mode == "tun" {
			return
		}
	}
	if err := tun.Cleanup(); err != nil {
		fmt.Fprintln(os.Stderr, "TUN: can't remove the kill switch:", err)
	}
}

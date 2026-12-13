package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

const AppRoutesFile = "app-routes.json"

// AppRoute selects Direct or the exact subscription entry. Never persist a list
// index or a fuzzy query, both of which may change after a refresh.
type AppRoute struct {
	Group   string `json:"group,omitempty"`
	Server  string `json:"server,omitempty"`
	Direct  bool   `json:"direct,omitempty"`
	IP      string `json:"ip,omitempty"`
	Domain  string `json:"domain,omitempty"`
	Process string `json:"process,omitempty"`
}

type AppRoutes map[string]AppRoute

// Keep shared sign-in and CDN domains out of these lists. In particular,
// matching all of google.com or googleapis.com would mix unrelated apps.
var serviceDomains = map[string][]string{
	"Gemini":   {"gemini.google.com", "generativelanguage.googleapis.com", "aistudio.google.com", "alkalimakersuite-pa.clients6.google.com"},
	"YouTube":  {"youtube.com", "youtu.be", "youtube-nocookie.com", "youtubeeducation.com", "googlevideo.com", "ytimg.com", "youtubei.googleapis.com", "youtube.googleapis.com", "yt3.ggpht.com", "yt4.ggpht.com", "yt3.googleusercontent.com"},
	"ChatGPT":  {"chatgpt.com", "openai.com", "oaistatic.com", "oaiusercontent.com"},
	"Claude":   {"claude.ai", "claude.com", "anthropic.com", "claudeusercontent.com"},
	"Discord":  {"discord.com", "discord.gg", "discordapp.com", "discordapp.net", "discord.media", "discordcdn.com"},
	"Telegram": {"telegram.org", "telegram.me", "t.me", "telegram-cdn.org"},
}

func AppPresets() []string { return slices.Sorted(maps.Keys(serviceDomains)) }

func LoadAppRoutes(dir string) (AppRoutes, error) {
	data, err := readFile(dir, AppRoutesFile, maxConfig)
	if errors.Is(err, os.ErrNotExist) {
		return AppRoutes{}, nil
	}
	if err != nil {
		return nil, err
	}
	var a AppRoutes
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return nil, fmt.Errorf("%s: %w", AppRoutesFile, err)
	}
	if a == nil || dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("%s: expected one object", AppRoutesFile)
	}
	if err := a.validate(); err != nil {
		return nil, err
	}
	return a, nil
}

// Revision lets the panel distinguish saved edits from the rules actually
// loaded by the service without publishing app names in its status file.
func (a AppRoutes) Revision() string {
	data, _ := json.Marshal(a)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (a AppRoutes) Save(dir string) error {
	if Confined() {
		return fmt.Errorf("the TUN service cannot write %s", AppRoutesFile)
	}
	if err := a.validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > maxConfig {
		return fmt.Errorf("%s too large", AppRoutesFile)
	}
	return WriteFileAtomic(filepath.Join(dir, AppRoutesFile), b, 0600)
}

func AppDomain(raw string) (string, error) {
	host, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if err != nil || !strings.Contains(host, ".") || strings.HasSuffix(host, ".") || strings.HasPrefix(host, ".") || strings.Contains(host, "..") || len(host) > 253 {
		return "", errors.New("Enter a domain such as example.com")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return "", errors.New("Enter a domain instead of an IP address")
	}
	return host, nil
}

// AppIP uses a single identity for a host and its full-length prefix.
// Reject host bits instead of silently extending a rule to the entire subnet.
func AppIP(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if addr, err := netip.ParseAddr(raw); err == nil && addr.Zone() == "" {
		return addr.Unmap().String(), nil
	}
	prefix, err := netip.ParsePrefix(raw)
	if err != nil || prefix.Addr().Is4In6() {
		return "", errors.New("Enter an IP address or CIDR subnet")
	}
	if prefix != prefix.Masked() {
		return "", fmt.Errorf("Use the network address %s", prefix.Masked())
	}
	if prefix.IsSingleIP() {
		return prefix.Addr().String(), nil
	}
	return prefix.String(), nil
}

func (a AppRoutes) validate() error {
	for name, r := range a {
		validTarget := r.Group != "" && r.Server != ""
		if r.Direct {
			validTarget = r.Group == "" && r.Server == ""
		}
		if strings.TrimSpace(name) == "" || !validTarget {
			return fmt.Errorf("%s: each app needs either direct or a group and server", AppRoutesFile)
		}
		n := 0
		if serviceDomains[name] != nil {
			n++
		}
		if r.IP != "" {
			n++
			if ip, err := AppIP(r.IP); err != nil || ip != r.IP {
				return fmt.Errorf("%s: invalid IP address or subnet", AppRoutesFile)
			}
		}
		if r.Domain != "" {
			n++
			if host, err := AppDomain(r.Domain); err != nil || host != r.Domain {
				return fmt.Errorf("%s: invalid domain", AppRoutesFile)
			}
		}
		if r.Process != "" {
			if strings.TrimSpace(r.Process) != r.Process || strings.ContainsAny(r.Process, "\r\n\x00") {
				return fmt.Errorf("%s: invalid executable", AppRoutesFile)
			}
			n++
		}
		if n != 1 {
			return fmt.Errorf("%s: choose one preset, domain, IP or executable per route", AppRoutesFile)
		}
	}
	return nil
}

// Resolve deliberately refuses a missing or ambiguous identity.
func (r AppRoute) Resolve(entries []Entry) (Entry, bool) {
	var found Entry
	for _, e := range entries {
		if e.Group == r.Group && e.Server.Name == r.Server {
			if found.Server != nil {
				return Entry{}, false
			}
			found = e
		}
	}
	return found, found.Server != nil
}

// Apply appends TUN-only rules after explicit user rules and before the
// default. Custom domains and presets precede networks, then process rules.
func (a AppRoutes) Apply(base *Rules, state *State) (*Rules, []string) {
	if len(a) == 0 {
		return base, nil
	}
	entries := state.Entries()
	out := *base
	out.Rules = slices.Clone(base.Rules)
	var notes []string
	names := slices.Sorted(maps.Keys(a))
	priority := func(r AppRoute) int {
		const maxPrefixBits = 128
		if r.Process != "" {
			return -1
		}
		// Within each address family the longest prefix wins.
		if r.IP != "" {
			if p, err := netip.ParsePrefix(r.IP); err == nil {
				return p.Bits()
			}
			return maxPrefixBits
		}
		return maxPrefixBits + 1 + len(r.Domain)
	}
	slices.SortStableFunc(names, func(x, y string) int { return priority(a[y]) - priority(a[x]) })
	for _, name := range names {
		r := a[name]
		rule := Rule{Name: "App · " + name, Inbound: StringList{"tun"}, Outbound: "block"}
		if r.Direct {
			rule.Outbound = "direct"
		} else if e, ok := r.Resolve(entries); ok {
			// This temporary index is valid only for this build's state snapshot.
			rule.Outbound = "server:" + strconv.Itoa(e.Index)
		} else {
			notes = append(notes, fmt.Sprintf("app route %q: assigned server missing or ambiguous, blocking matching traffic", name))
		}
		switch {
		case r.IP != "":
			rule.IP = StringList{r.IP}
		case r.Process != "":
			rule.Process = StringList{r.Process}
		case r.Domain != "":
			rule.Domain = StringList{"domain:" + r.Domain}
		default:
			for _, host := range serviceDomains[name] {
				rule.Domain = append(rule.Domain, "domain:"+host)
			}
		}
		out.Rules = append(out.Rules, rule)
	}
	return &out, notes
}

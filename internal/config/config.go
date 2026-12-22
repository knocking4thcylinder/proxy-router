// Package config loads the user-editable settings (config.yaml), the routing
// rules file (routing.yaml) and the CLI-managed state (state.json).
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Dir returns the directory holding all proxy-router files.
// $PROXY_ROUTER_HOME overrides the default (~/.config/proxy-router).
//
// As root it's always ~/.config/proxy-router of the user root works for
// (TargetUser): the environment may have come from that user (sudo -E,
// sudoers env_keep), so it isn't trusted. Pass --dir for anything else.
func Dir() (string, error) {
	if os.Geteuid() == 0 {
		u, err := rootUser()
		if err != nil {
			return "", err
		}
		return filepath.Join(u.HomeDir, ".config", "proxy-router"), nil
	}
	if d := os.Getenv("PROXY_ROUTER_HOME"); d != "" {
		return d, nil
	}
	if runtime.GOOS == "windows" {
		d, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(d, "proxy-router"), nil
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "proxy-router"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "proxy-router"), nil
}

// DefaultPingDownloadParallel is the default limit on simultaneous ping downloads.
const DefaultPingDownloadParallel = 4

// Config is config.yaml.
type Config struct {
	Listen struct {
		Socks string `yaml:"socks"`
		HTTP  string `yaml:"http"`
		// Login required by both, if set. Listening beyond loopback needs
		// one, or AllowOpen.
		User      string `yaml:"user"`
		Password  string `yaml:"password"`
		AllowOpen bool   `yaml:"allow_open"`
	} `yaml:"listen"`
	// Path to the routing rules file, relative to the config directory.
	Rules string `yaml:"rules"`
	// Xray log level: debug, info, warning, error, none.
	LogLevel string `yaml:"log_level"`
	// Print one line per connection showing which outbound handled it.
	AccessLog bool `yaml:"access_log"`
	// Refresh subscriptions older than this when `run` starts. 0 disables.
	UpdateInterval Duration `yaml:"update_interval"`
	// Refresh service domain lists independently of application releases.
	AutoUpdateDomains bool `yaml:"auto_update_domains"`
	// Install new proxy-router releases in the background.
	AutoUpdate struct {
		Enabled bool `yaml:"enabled"`
		// How often to check GitHub. 0 disables checking.
		Interval Duration `yaml:"interval"`
		// Which releases to follow: "auto" (the channel of this build),
		// "stable" or "nightly".
		Channel string `yaml:"channel"`
	} `yaml:"auto_update"`
	// Network interface for proxy-router's own connections: "auto" (bypass
	// another VPN's tunnel if one owns the default route), "none", or a name.
	BindInterface string `yaml:"bind_interface"`
	// User-Agent for subscription requests unless overridden per subscription.
	UserAgent string `yaml:"user_agent"`
	Geo       struct {
		GeoIP   string `yaml:"geoip"`
		GeoSite string `yaml:"geosite"`
	} `yaml:"geo"`
	Ping struct {
		URL     string   `yaml:"url"`
		Timeout Duration `yaml:"timeout"`
		// Max simultaneous tests against one server IP. Providers often
		// put many "servers" behind one entry point that drops bursts.
		PerEndpoint int `yaml:"per_endpoint"`
		// Max simultaneous downloads within the overall and per-endpoint limits.
		DownloadParallel int `yaml:"download_parallel"`
		// Downloaded through each server after the latency test: a server
		// whose transfer stalls fails (censors cutting connections after
		// ~16 KB), and how fast it arrives ranks "use --fastest". Empty
		// disables.
		DownloadURL string `yaml:"download_url"`
	} `yaml:"ping"`

	// After "use --fastest", a running proxy-router watches its connections
	// to the server it picked; when they show trouble, it checks the server
	// and switches to the fastest working one if it stopped carrying
	// traffic.
	AutoSwitch struct {
		Enabled bool `yaml:"enabled"`
		// How long a connection may sit with data stopped mid-transfer (or
		// a handshake unanswered) before the server is checked.
		Stall Duration `yaml:"stall"`
		// Failed checks in a row before switching.
		Failures int `yaml:"failures"`
		// A check fails if ping.download_url takes longer than this.
		Timeout Duration `yaml:"timeout"`
		// How often a server whose connections can't be watched (XHTTP
		// over HTTP/3, mKCP, WireGuard) is checked instead. Hysteria is
		// watched for some trouble but still checked every 5 intervals.
		// 0 turns auto-switching off.
		Interval Duration `yaml:"interval"`
	} `yaml:"auto_switch"`

	// Destinations that always use the system's own routing: never proxied
	// and never pinned to an interface. Keeps Tailscale and other VPNs'
	// private ranges reachable.
	SystemRoute []string `yaml:"system_route"`

	// Resolve destination names here (DNS-over-HTTPS through the tunnel)
	// and send servers IPs, instead of letting each server resolve them.
	// Servers' own resolvers can return broken answers: with the default
	// subscription, YouTube failed through every server until this was on.
	ResolveLocally bool `yaml:"resolve_locally"`

	// Older generated files explicitly enabled plaintext fallback. Accept
	// the key so they still load, but never downgrade after a DoH failure.
	LegacySystemDNSFallback bool `yaml:"system_dns_fallback"`

	// Happ's advanced settings.
	Fragment    Fragment `yaml:"fragment"`
	Noises      Noises   `yaml:"noises"`
	Mux         Mux      `yaml:"mux"`
	PreferredIP string   `yaml:"preferred_ip"` // auto, ipv4, ipv6, ipv4v6, ipv6v4
	TUN         TUN      `yaml:"tun"`

	// Warnings holds settings that were overridden while loading, for the
	// CLI to show. It isn't part of config.yaml.
	Warnings []string `yaml:"-"`

	dir      string
	assetDir string
}

func defaults() *Config {
	c := &Config{}
	c.Listen.Socks = "127.0.0.1:10808"
	c.Listen.HTTP = "127.0.0.1:10809"
	c.Rules = "routing.yaml"
	c.LogLevel = "warning"
	c.BindInterface = "auto"
	c.UpdateInterval = Duration(12 * time.Hour)
	c.AutoUpdateDomains = true
	c.AutoUpdate.Enabled = true
	c.AutoUpdate.Interval = Duration(24 * time.Hour)
	c.AutoUpdate.Channel = "auto"
	c.Geo.GeoIP = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat"
	c.Geo.GeoSite = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat"
	c.Ping.URL = "https://www.gstatic.com/generate_204"
	c.Ping.Timeout = Duration(5 * time.Second)
	c.Ping.PerEndpoint = 2
	c.Ping.DownloadParallel = DefaultPingDownloadParallel
	c.Ping.DownloadURL = "https://speed.cloudflare.com/__down?bytes=262144"
	c.AutoSwitch.Enabled = true
	c.AutoSwitch.Stall = Duration(10 * time.Second)
	c.AutoSwitch.Interval = Duration(time.Minute)
	c.AutoSwitch.Failures = 2
	c.AutoSwitch.Timeout = Duration(15 * time.Second)
	c.SystemRoute = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48", "domain:ts.net"}
	c.Fragment = Fragment{Packets: "tlshello", Length: Range{50, 100}, Delay: Range{10, 20}, MaxSplit: Range{3, 6}}
	c.Mux = Mux{Concurrency: 8, XUDPConcurrency: 16, XUDPProxyUDP443: "reject"}
	c.PreferredIP = "ipv4"
	c.ResolveLocally = true
	c.TUN.MTU = 1500
	c.TUN.KillSwitch = true
	return c
}

// Load reads config.yaml from dir. A missing file yields the defaults.
func Load(dir string) (*Config, error) {
	c := defaults()
	c.dir = dir
	if confined.on {
		c.assetDir = confined.assetDir
	}
	data, err := readFile(dir, "config.yaml", maxConfig)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := decodeStrict(data, c); err != nil {
		return nil, fmt.Errorf("config.yaml: %w", err)
	}
	if c.LegacySystemDNSFallback {
		c.Warnings = append(c.Warnings, "system_dns_fallback is ignored. Server lookups now require DNS over HTTPS.")
	}
	if err := c.validateTweaks(); err != nil {
		return nil, fmt.Errorf("config.yaml: %w", err)
	}
	if err := c.validateAutoSwitch(); err != nil {
		return nil, fmt.Errorf("config.yaml: %w", err)
	}
	if err := c.validateAutoUpdate(); err != nil {
		return nil, fmt.Errorf("config.yaml: %w", err)
	}
	if confined.on && (!filepath.IsLocal(c.Rules) || strings.HasPrefix(c.Rules, "~")) {
		return nil, fmt.Errorf("config.yaml: rules: the TUN service only reads rules files inside %s, not %q", dir, c.Rules)
	}
	for _, e := range c.SystemRoute {
		if err := checkGeoRef(e); err != nil {
			return nil, fmt.Errorf("config.yaml: system_route: %w", err)
		}
	}
	return c, nil
}

func (c *Config) validateAutoSwitch() error {
	if u := c.Ping.DownloadURL; u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("ping.download_url must be an http(s) URL")
	}
	if c.AutoSwitch.Interval == 0 {
		if c.AutoSwitch.Enabled {
			c.Warnings = append(c.Warnings,
				"auto_switch.interval is 0, so auto-switching is off; set an interval to enable it")
		}
		c.AutoSwitch.Enabled = false
	}
	a := c.AutoSwitch
	switch {
	case a.Interval != 0 && a.Interval.D() < 15*time.Second:
		return errors.New("auto_switch.interval must be at least 15s (or 0 to disable)")
	case a.Stall.D() < 2*time.Second:
		return errors.New("auto_switch.stall must be at least 2s")
	case a.Failures < 1:
		return errors.New("auto_switch.failures must be at least 1")
	case a.Timeout.D() < time.Second:
		return errors.New("auto_switch.timeout must be at least 1s")
	}
	return nil
}

func (c *Config) validateAutoUpdate() error {
	switch c.AutoUpdate.Channel {
	case "", "auto":
		c.AutoUpdate.Channel = "auto"
	case "stable", "nightly":
	default:
		return errors.New(`auto_update.channel must be "auto", "stable" or "nightly"`)
	}
	if c.AutoUpdate.Interval == 0 {
		c.AutoUpdate.Enabled = false
		return nil
	}
	if c.AutoUpdate.Enabled && c.AutoUpdate.Interval.D() < time.Hour {
		return errors.New("auto_update.interval must be at least 1h (or 0 to disable)")
	}
	return nil
}

// Dir is the directory the config was loaded from.
func (c *Config) Dir() string { return c.dir }

// AssetDir holds geoip.dat / geosite.dat: assets/ in the config
// directory, or the root-owned one given to Confine.
func (c *Config) AssetDir() string {
	if c.assetDir != "" {
		return c.assetDir
	}
	return filepath.Join(c.dir, "assets")
}

// RulesPath resolves the rules file path.
func (c *Config) RulesPath() string { return c.resolve(c.Rules) }

func (c *Config) resolve(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	if p[0] == '~' {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return filepath.Join(c.dir, p)
}

func decodeStrict(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err := dec.Decode(v)
	if errors.Is(err, io.EOF) {
		return nil // empty file
	}
	if err != nil && confined.on {
		// The service's log may be readable by others (adm, admin); don't
		// copy values from the user's files into it.
		err = errors.New(yamlSnippet.ReplaceAllString(err.Error(), "`...`"))
	}
	return err
}

// yamlSnippet matches the values yaml.v3 quotes in its errors.
var yamlSnippet = regexp.MustCompile("`[^`]*`")

// Duration is a time.Duration that reads "12h", "30m" or "0" from YAML.
type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Value == "0" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: bad duration %q (use e.g. 30s, 12h)", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
}

func (d Duration) D() time.Duration { return time.Duration(d) }

// sudoUser returns the user a process running as root works for (sudo,
// pkexec, or --uid; see TargetUser), or nil.
func sudoUser() *user.User {
	u, _ := TargetUser()
	return u
}

// Size limits for files read by the root service.
const (
	maxConfig = 4 << 20
	maxState  = 64 << 20
)

// confined is set by Confine.
var confined confinement

type confinement struct {
	on            bool
	dir, assetDir string
	uid           int
}

// Confine puts this process, running as root, in the TUN service's mode:
// config.yaml, the rules file and state.json are read from dir only
// through readConfined (no symlinks, regular files owned by uid, size
// capped), nothing is ever written there, and geo files live in assetDir,
// a root-owned directory, instead of dir/assets.
func Confine(dir string, uid int, assetDir string) {
	confined.on, confined.dir, confined.uid, confined.assetDir = true, filepath.Clean(dir), uid, assetDir
}

// Confined reports whether Confine was called.
func Confined() bool { return confined.on }

// readFile reads dir/name, through readConfined when confined.
func readFile(dir, name string, max int64) ([]byte, error) {
	if !confined.on {
		return os.ReadFile(filepath.Join(dir, name))
	}
	if filepath.Clean(dir) != confined.dir {
		return nil, fmt.Errorf("%s: the TUN service only reads files in %s", filepath.Join(dir, name), confined.dir)
	}
	return readConfined(dir, name, confined.uid, max)
}

// readPath is readFile for a path that has to be inside the confined
// directory.
func readPath(path string, max int64) ([]byte, error) {
	if !confined.on {
		return os.ReadFile(path)
	}
	rel, err := filepath.Rel(confined.dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%s: the TUN service only reads files in %s", path, confined.dir)
	}
	return readConfined(confined.dir, rel, confined.uid, max)
}

// ReadUserFile reads a small file from the user's directory. As root it
// goes through readConfined with the sudo user as the owner, and refuses
// in the TUN service, which reads nothing there but its config.
func ReadUserFile(dir, name string) ([]byte, error) {
	const max = 1 << 20
	switch {
	case confined.on:
		return nil, errors.New("the TUN service doesn't read " + name)
	case os.Geteuid() != 0:
		return os.ReadFile(filepath.Join(dir, name))
	}
	u := sudoUser()
	if u == nil {
		return readConfined(dir, name, 0, max)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return nil, err
	}
	return readConfined(dir, name, uid, max)
}

// GiveBack hands a file or directory created as root under sudo back to
// the user, so running as root doesn't leave root-owned files behind.
func GiveBack(path string) {
	if o := giveBackTo(); o != nil {
		_ = os.Lchown(path, o.uid, o.gid)
	}
}

type ids struct{ uid, gid int }

// giveBackTo is who files written as root belong to: the sudo user, or
// nobody (keep root's) in the TUN service, which only writes to its own
// root-owned directories.
func giveBackTo() *ids {
	if confined.on {
		return nil
	}
	u := sudoUser()
	if u == nil {
		return nil
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return nil
	}
	return &ids{uid, gid}
}

// WriteFileAtomic writes via a temp file so readers never see partial data.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	_, err := WriteReaderAtomic(path, bytes.NewReader(data), perm)
	return err
}

// WriteReaderAtomic is WriteFileAtomic for data from r; it returns the
// number of bytes written.
func WriteReaderAtomic(path string, r io.Reader, perm os.FileMode) (int64, error) {
	if confined.on {
		if rel, err := filepath.Rel(confined.dir, path); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return 0, fmt.Errorf("%s: the TUN service doesn't write to %s", path, confined.dir)
		}
	}
	return writeAtomic(path, r, perm, giveBackTo())
}

func randomSuffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

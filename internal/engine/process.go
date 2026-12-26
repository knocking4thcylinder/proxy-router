package engine

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/app/dispatcher"
	xrouter "github.com/xtls/xray-core/app/router"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/policy"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/features/stats"
)

// Xray normally does a fresh OS lookup for each process rule. During an
// upgrade the owner can disappear or change between those lookups. Take one
// snapshot per TUN flow and let Xray evaluate the other conditions, priority
// and balancers as usual. These attributes come only from the OS, never
// from sniffed headers.
type processRule struct {
	key      string
	patterns []string
	protect  bool
}

type processRouter struct {
	routing.Router
	rules []processRule
}

func prepareProcessRules(pb *core.Config) ([]processRule, error) {
	for i, app := range pb.App {
		if app.Type != serial.GetMessageType(&xrouter.Config{}) {
			continue
		}
		raw, err := app.GetInstance()
		if err != nil {
			return nil, err
		}
		cfg := raw.(*xrouter.Config)
		var matches []processRule
		protected := false
		for _, rule := range cfg.Rule {
			if len(rule.Process) == 0 || !slices.Equal(rule.InboundTag, []string{"tun"}) {
				continue
			}
			m := processRule{key: "process-" + strconv.Itoa(len(matches)), patterns: rule.Process, protect: rule.GetTag() != "direct"}
			matches = append(matches, m)
			protected = protected || m.protect
			rule.Process = nil
			rule.Attributes = map[string]string{m.key: "^yes$"}
		}
		if len(matches) == 0 {
			return nil, nil
		}
		if protected {
			// Build always puts the default last. Keep explicit routing,
			// including DNS and domain/IP overrides, ahead of this guard.
			cfg.Rule = slices.Insert(cfg.Rule, len(cfg.Rule)-1, &xrouter.RoutingRule{
				InboundTag: []string{"tun"}, Attributes: map[string]string{"unsafe-process": "^yes$"},
				TargetTag: &xrouter.RoutingRule_Tag{Tag: "block"},
			})
		}
		pb.App[i] = serial.ToTypedMessage(cfg)
		return matches, nil
	}
	return nil, fmt.Errorf("missing TUN router")
}

// Wire in the process-aware router before the instance starts accepting
// connections. Keep Xray's own dispatcher and its configured managers.
func installProcessRouter(inst *core.Instance, rules []processRule) error {
	if len(rules) == 0 {
		return nil
	}
	d, ok := inst.GetFeature(routing.DispatcherType()).(*dispatcher.DefaultDispatcher)
	if !ok {
		return fmt.Errorf("TUN process rules require the Xray dispatcher")
	}
	r := &processRouter{inst.GetFeature(routing.RouterType()).(routing.Router), rules}
	return d.Init(&dispatcher.Config{}, inst.GetFeature(outbound.ManagerType()).(outbound.Manager),
		r, inst.GetFeature(policy.ManagerType()).(policy.Manager), inst.GetFeature(stats.ManagerType()).(stats.Manager))
}

func (r *processRouter) PickRoute(ctx routing.Context) (routing.Route, error) {
	if ctx.GetInboundTag() == "tun" {
		ctx = &processContext{Context: ctx, rules: r.rules}
	}
	return r.Router.PickRoute(ctx)
}

type processContext struct {
	routing.Context
	rules []processRule
	attrs map[string]string
}

// Look up the owner only if routing actually reaches a process rule.
func (c *processContext) GetAttributes() map[string]string {
	if c.attrs == nil {
		pid, exe := flowOwner(c.Context)
		c.attrs = processAttributes(c.rules, runtime.GOOS, pid, exe)
	}
	return c.attrs
}

func flowOwner(ctx routing.Context) (int, string) {
	src, dst := ctx.GetSourceIPs(), ctx.GetTargetIPs()
	if len(src) == 0 || len(dst) == 0 {
		return 0, ""
	}
	network := "tcp"
	if ctx.GetNetwork() == xnet.Network_UDP {
		network = "udp"
	} else if ctx.GetNetwork() != xnet.Network_TCP {
		return 0, ""
	}
	pid, _, exe, err := xnet.FindProcess(network, src[0].String(), uint16(ctx.GetSourcePort()), dst[0].String(), uint16(ctx.GetTargetPort()))
	if err != nil {
		return 0, ""
	}
	return pid, exe
}

func processAttributes(rules []processRule, platform string, pid int, exe string) map[string]string {
	attrs := make(map[string]string)
	if pid <= 0 || exe == "" {
		attrs["unsafe-process"] = "yes"
		return attrs
	}
	if platform == "windows" {
		exe = strings.ReplaceAll(exe, `\`, "/")
	}
	protectedExe := exe
	switch platform {
	case "windows":
		protectedExe = strings.ToLower(exe)
	case "linux":
		protectedExe = strings.TrimSuffix(exe, " (deleted)")
	}
	// Some installers rename the running image before replacing it.
	original := backupSuffix.ReplaceAllString(protectedExe, "")
	for _, rule := range rules {
		for _, pattern := range rule.patterns {
			p, current := pattern, exe
			if p == "xray/" {
				self, err := os.Executable()
				if err != nil {
					continue
				}
				p = self
			}
			if platform == "windows" {
				p = strings.ReplaceAll(p, `\`, "/")
				if rule.protect {
					p = strings.ToLower(p)
				}
			}
			if rule.protect {
				current = protectedExe
			}
			match := matchesProcess(platform, pid, p, current)
			if !match && rule.protect {
				match = original != current && matchesProcess(platform, pid, p, original) ||
					matchesUpdate(platform, p, original)
				if !match && ambiguousMove(p, original) {
					attrs["unsafe-process"] = "yes"
				}
			}
			if match {
				attrs[rule.key] = "yes"
				break
			}
		}
	}
	return attrs
}

func matchesProcess(platform string, pid int, p, exe string) bool {
	switch {
	case p == "self/":
		return pid == os.Getpid()
	case strings.HasSuffix(p, "/"):
		return strings.HasPrefix(exe, p)
	case strings.Contains(p, "/"):
		return p == exe
	}
	name := path.Base(exe)
	if platform == "windows" {
		name = strings.TrimSuffix(name, ".exe")
	}
	return name == strings.TrimSuffix(p, ".exe")
}

var backupSuffix = regexp.MustCompile(`\.(old(-[0-9]+)?|bak)$`)

// Only protected rules can follow a replacement or an app-specific updater.
func matchesUpdate(platform, p, exe string) bool {
	if strings.HasSuffix(p, "/") {
		// Compare folder boundaries even when the new version has helpers
		// several directories below the matched folder.
		rest := exe
		for range strings.Count(p, "/") {
			_, tail, ok := strings.Cut(rest, "/")
			if !ok {
				return false
			}
			rest = tail
		}
		return sameVersionedProgram(p, strings.TrimSuffix(exe, rest))
	}
	if strings.Contains(p, "/") && path.Base(p) == path.Base(exe) && sameVersionedProgram(p, exe) {
		return true
	}
	if platform != "windows" || path.Base(exe) != "update.exe" {
		return false
	}
	// Squirrel installs <app>/Update.exe next to app-<version>/<app>.exe.
	// Never match Update.exe globally or assume a shared bin is app-specific.
	root := path.Dir(exe)
	if !strings.Contains(p, "/") {
		return path.Base(root) == strings.TrimSuffix(p, ".exe")
	}
	dir := path.Dir(p)
	if strings.HasPrefix(path.Base(dir), "app-") && versionDir.MatchString(path.Base(dir)) {
		return path.Dir(dir) == root
	}
	return dir == root && path.Base(root) == strings.TrimSuffix(path.Base(p), ".exe")
}

func ambiguousMove(p, exe string) bool {
	if strings.HasSuffix(p, ".app/") {
		return strings.Contains(exe, "/"+path.Base(p)+"/") ||
			strings.HasPrefix(exe, strings.TrimSuffix(p, "/")+".")
	}
	return strings.Contains(p, "/") && !strings.HasSuffix(p, "/") && path.Base(p) == path.Base(exe)
}

var versionDir = regexp.MustCompile(`^(app-|v)?[0-9]+(\.[0-9]+)+([-+][0-9A-Za-z.-]+)?$`)

// Follow only a changed version directory within the same installation.
// Never expand a Direct exception, or route an entire shared bin directory.
func sameVersionedProgram(old, current string) bool {
	a, b := strings.Split(old, "/"), strings.Split(current, "/")
	if len(a) != len(b) || len(a) < 4 {
		return false
	}
	for i := 2; i < len(a)-1; i++ {
		if a[i] == b[i] {
			continue
		}
		return slices.Equal(a[:i], b[:i]) && slices.Equal(a[i+1:], b[i+1:]) &&
			(a[i-1] == "versions" || versionDir.MatchString(a[i]) && versionDir.MatchString(b[i]))
	}
	return false
}

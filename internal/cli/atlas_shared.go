//go:build windows || (cgo && (darwin || linux))

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/update"
)

func managedCommandDirs(home string) []string {
	root := filepath.Join(home, ".t3", "tools")
	tools, _ := os.ReadDir(root)
	var dirs []string
	for _, tool := range tools {
		if !tool.IsDir() {
			continue
		}
		dir := filepath.Join(root, tool.Name(), runtime.GOOS+"-"+runtime.GOARCH, "versions")
		versions, _ := os.ReadDir(dir)
		for _, version := range versions {
			if version.IsDir() {
				dirs = append(dirs, filepath.Join(dir, version.Name()))
			}
		}
	}
	return dirs
}

type appMatch struct {
	label, tab, example, path string
}

var (
	domainMatch  = appMatch{"Domain", "Services", "Search services or paste a URL", "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M2 12h20M12 2C6 7 6 17 12 22 18 17 18 7 12 2"}
	commandMatch = appMatch{"CLI", "CLI", "Search commands or paths", "M4 5l7 7-7 7M12 19h8"}
	processMatch = appMatch{"Desktop app", "Apps", "Search installed apps", "M3 4h18v13H3zM12 17v4M8 21h8"}
	ipMatch      = appMatch{"IP or subnet", "IP", "203.0.113.8 or 2001:db8::/64", "M3 4h18v6H3zM3 14h18v6H3zM7 7h1M7 17h1"}
)

type appRouteDraft struct {
	kind   appMatch
	value  string
	manual bool
}

func (d appRouteDraft) edit() (appRouteEdit, error) {
	value := strings.TrimSpace(d.value)
	var edit appRouteEdit
	switch d.kind {
	case domainMatch:
		if strings.Contains(value, "://") {
			u, err := url.Parse(value)
			if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
				return edit, fmt.Errorf("Use a website address or domain")
			}
			value = u.Hostname()
		}
		host, err := config.AppDomain(value)
		if err != nil {
			return edit, err
		}
		edit.name, edit.route.Domain = "domain:"+host, host
	case ipMatch:
		ip, err := config.AppIP(value)
		if err != nil {
			return edit, err
		}
		edit.name, edit.route.IP = "ip:"+ip, ip
	case processMatch, commandMatch:
		if value == "" || strings.ContainsAny(value, "\r\n\x00") {
			return edit, fmt.Errorf("Enter an executable name or path")
		}
		if runtime.GOOS == "darwin" && strings.HasPrefix(value, "/") && strings.HasSuffix(value, ".app") {
			value += "/"
		}
		edit.name, edit.route.Process = "process:"+value, value
	default:
		return edit, fmt.Errorf("Choose a match type")
	}
	return edit, nil
}

type appRouteEdit struct {
	name  string
	route config.AppRoute
}

func (e appRouteEdit) title() string {
	switch {
	case e.route.Domain != "":
		return e.route.Domain
	case e.route.Process != "":
		return e.route.Process
	case e.route.IP != "":
		return e.route.IP
	}
	return e.name
}

// An empty target follows the default. Direct never uses a reserved server
// name, so a subscription entry called "Direct" still works normally.
type appTarget struct {
	serverID
	direct bool
}

func (t appTarget) apply(r *config.AppRoute) {
	r.Group, r.Server, r.Direct = t.Group, t.Name, t.direct
}

// Use the same group/name identity as state.json. Never store subscription
// URLs, server credentials or a position in a periodically replaced list.
type serverID struct{ Group, Name string }
type pickerPrefs struct {
	Saved  []serverID
	Recent []serverID
}

const pickerFile = "panel-servers.json"

func (f *pickerPrefs) load(dir string) {
	b, err := os.ReadFile(filepath.Join(dir, pickerFile))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var prefs pickerPrefs
	if err == nil {
		err = json.Unmarshal(b, &prefs)
	}
	if err != nil {
		notify("Couldn't read saved servers", err.Error())
		return
	}
	*f = prefs
}

func (f *pickerPrefs) store(dir string) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(filepath.Join(dir, pickerFile), data, 0600)
}

func (f *pickerPrefs) remember(id serverID) {
	f.Recent = append([]serverID{id}, slices.DeleteFunc(f.Recent, func(s serverID) bool { return s == id })...)
	f.Recent = f.Recent[:min(len(f.Recent), 20)]
}

// Only drop decorative globe prefixes from the displayed label. The full
// name (including the emoji) remains part of the server identity.
func panelLabel(name string) (string, string) {
	flag, label := splitFlag(name)
	label = strings.TrimSpace(strings.TrimLeft(label, "🌐🌍🌎🌏️"))
	if label == "" {
		label = name
	}
	return flag, label
}

func panelCountryName(flag string) string {
	if flag == "" {
		return "No country"
	}
	code := flagCode(flag)
	if region, err := language.ParseRegion(code); err == nil {
		return display.English.Regions().Name(region)
	}
	return code
}

func panelLatest(client *update.Client, channel string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var rel *update.Release
	var err error
	if channel == update.NightlyChannel {
		rel, err = client.Nightly(ctx)
	} else {
		rel, err = client.Latest(ctx)
	}
	if err != nil {
		return ""
	}
	return rel.Version()
}

type desktopApp struct {
	Name    string
	Process string
}

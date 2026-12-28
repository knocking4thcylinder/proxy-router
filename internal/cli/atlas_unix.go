//go:build cgo && (darwin || linux)

package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
)

func (p *panel) atlasState() (atlasState, error) {
	t := p.t
	m := t.model()
	st, live := readRunStatus(t.dir)
	if !live {
		st = runStatus{}
	}
	a := atlasState{
		Status: m.status, Icon: m.icon, Problem: m.actionErr,
		Connected: m.connected, Foreground: m.foreground, Tun: m.tun, Busy: m.busy,
		Auto: m.auto || m.autoSet, Login: m.autostart, Outdated: m.outdated,
		Current: serverID{m.selGroup, m.selName},

		Addresses: map[string]string{}, Rules: []atlasRule{}, Servers: []atlasServer{},
	}
	if cfg, cfgErr := config.Load(t.dir); cfgErr == nil {
		if rules, rulesErr := config.LoadRules(cfg.RulesPath()); rulesErr == nil {
			a.Default = rules.Default
		} else {
			a.Problem = rulesErr.Error()
			a.Default = ""
		}
	}
	if m.proxyError != "" && a.Problem == "" {
		a.Problem = m.proxyError
	}
	if m.configErr != "" {
		a.Problem = m.configErr
	}
	for _, addr := range m.addrs {
		a.Addresses[addr.label] = addr.addr
	}
	routes, err := config.LoadAppRoutes(t.dir)
	if err != nil {
		a.Problem = err.Error()
		routes = config.AppRoutes{}
	} else {
		a.Revision = routes.Revision()
	}
	a.Note = appStatus(m.tun, st, routes)
	if live && st.Mode == "tun" && st.State == "running" && st.AppRevision == a.Revision && a.Revision != "" && st.BlockedApps == 0 {
		a.Note = fmt.Sprintf("%d rules live", len(routes))
		if len(routes) == 1 {
			a.Note = "1 rule live"
		}
	}
	if !m.tun {
		a.Note = "Proxy only · Rules paused"
	}
	if a.Revision == "" {
		a.Note = "Can’t read routing rules"
	}
	if m.busy || m.foreground || m.icon == "waiting" || m.icon == "alert" {
		a.Note = m.status
	}
	return populateAtlas(a, t.dir, p.prefs, routes)
}

func (p *panel) atlasAction(q atlasRequest) (any, error) {
	t := p.t
	switch q.Action {
	case "subAdd", "subUpdate", "subUpdateAll", "subRemove":
		if !t.beginAction("Updating subscriptions…") {
			return nil, errors.New("An action is already running")
		}
		defer t.endAction()
		return q.applyAtlas(t.dir, &p.prefs, t.selectServer)
	case "quitTray":
		return nil, requestTrayQuit(t.dir)
	case "select", "default", "auto", "experimental":
		if t.model().busy {
			return nil, errors.New("An action is already running")
		}
		return q.applyAtlas(t.dir, &p.prefs, t.selectServer)
	case "state":
		return p.atlasState()
	case "resources":
		images := map[string][]byte{}
		names := []string{"on", "off", "waiting"}
		for _, name := range quickServices {
			names = append(names, "app-"+strings.ToLower(name))
		}
		for _, name := range names {
			images[name], _ = trayIcons.ReadFile("icons/" + name + ".png")
		}
		return images, nil
	case "apps":
		return append([]desktopApp{}, listDesktopApps()...), nil
	case "commands":
		return append([]desktopApp{}, listCommands()...), nil
	case "login":
		return nil, setTrayAutostart(q.Enabled, t.exe, t.dir)
	case "folder":
		openFolder(t.dir)
	case "config":
		openText(filepath.Join(t.dir, "config.yaml"))
	case "log":
		openText(logPath(t.dir))
	case "rules":
		e, err := loadFromDir(t.dir)
		if err != nil {
			return nil, err
		}
		openText(e.cfg.RulesPath())
	case "fastest":
		if !t.beginAction("Testing servers…") {
			return nil, errors.New("An action is already running")
		}
		defer t.endAction()
		cmd := exec.Command(t.exe, "--dir", t.dir, "use", "--fastest")
		if _, err := cmd.Output(); err != nil {
			if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
				return nil, errors.New(lastLines(string(exit.Stderr), 4))
			}
			return nil, err
		}
		return nil, p.fastestSelected(t.dir)
	case "ping":
		e, err := loadFromDir(t.dir)
		if err != nil {
			return nil, err
		}
		if !t.beginAction("Testing servers…") {
			return nil, errors.New("An action is already running")
		}
		defer t.endAction()
		if len(e.state.Entries()) == 0 {
			return nil, errors.New("No servers to test")
		}
		opts, _ := e.pingOptions(16)
		opts.DownloadURL = ""
		results := engine.Ping(context.Background(), e.state.Entries(), opts)
		saveScanCache(t.dir, results, false, time.Now())
		if _, ok := pickFastest(results); !ok {
			return nil, errors.New("No server responded")
		}
	case "power", "mode", "update", "restart":
		m := t.model()
		if m.busy {
			return nil, errors.New("An action is already running")
		}
		if q.Action == "update" {
			t.manualUpdate(m.outdated)
			break
		}
		if m.foreground {
			return nil, errors.New("Stop the terminal session first")
		}
		if q.Action == "power" && m.connected {
			t.run("Disconnecting…", m.needRoot, "stop")
			break
		}
		if m.configErr != "" {
			return nil, errors.New(m.configErr)
		}
		if q.Action == "restart" {
			t.run("Updating service…", m.needRoot || m.tun, stageLocalBuild)
			break
		}
		if q.Action == "mode" {
			if m.tun == q.Enabled {
				break
			}
			if !m.connected {
				return nil, savePanelMode(t.dir, q.Enabled)
			}
			t.run("Switching mode…", true, "start", modeFlag(q.Enabled))
		} else {
			t.run("Connecting…", m.needRoot, "start", modeFlag(m.tun))
		}
	default:
		return q.applyAtlas(t.dir, &p.prefs, t.selectServer)
	}
	return nil, nil
}

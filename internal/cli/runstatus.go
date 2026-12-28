package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/netif"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
)

// runStatus is what a running proxy-router (foreground or service) reports
// in status.json for "proxy-router status".
type runStatus struct {
	PID     int       `json:"pid"`
	Version string    `json:"version,omitempty"`
	Started time.Time `json:"started"`
	Service bool      `json:"service"`
	// State is "waiting" (for network or another VPN), "blocked" (failed
	// the TUN startup check), or "running" (possibly with a ProxyError).
	State       string `json:"state"`
	Waiting     string `json:"waiting,omitempty"`
	Mode        string `json:"mode"` // "tun" or "proxy"
	AppRevision string `json:"app_revision,omitempty"`
	AppCount    int    `json:"app_count,omitempty"`
	BlockedApps int    `json:"blocked_apps,omitempty"`
	TUN         string `json:"tun,omitempty"`
	Via         string `json:"via,omitempty"`
	Note        string `json:"note,omitempty"`
	ProxyError  string `json:"proxy_error,omitempty"`
	Server      string `json:"server,omitempty"`
	// Auto: the server is replaced when it stops working ("use --fastest").
	Auto  bool   `json:"auto,omitempty"`
	Socks string `json:"socks,omitempty"`
	HTTP  string `json:"http,omitempty"`
}

var processStart = time.Now()

// systemRunDir holds status.json while proxy-router runs as root (the TUN
// service's RuntimeDirectory on Linux), so root never writes to the
// user's directory. "status" and the tray read it as the user.
func systemRunDir() string {
	if runtime.GOOS == "darwin" {
		return "/var/run/proxy-router"
	}
	return "/run/proxy-router"
}

// outsidePath is the TUN service's unix socket handing out sockets that
// leave around the TUN (see tun.ServeOutside).
func outsidePath() string { return filepath.Join(systemRunDir(), "outside.sock") }

// statusPath is where this process reports its status.
func statusPath(dir string) string {
	if os.Geteuid() == 0 {
		return filepath.Join(systemRunDir(), "status.json")
	}
	return filepath.Join(dir, "status.json")
}

// logPath is the user service's log; the TUN service logs to the journal
// (Linux) or service.SystemLog (macOS).
func logPath(dir string) string { return filepath.Join(dir, "proxy-router.log") }

func describeRun(e *env, o runOptions, state, waiting string) runStatus {
	st := runStatus{
		PID: os.Getpid(), Version: version(), Started: processStart, Service: o.service,
		State: state, Waiting: waiting, Mode: "proxy",
		Socks: e.cfg.Listen.Socks, HTTP: e.cfg.Listen.HTTP,
		Server: "(none)",
	}
	if en, _ := o.serverOverride(e); en != nil {
		st.Server = en.String()
	} else if cur, ok := e.state.Current(); ok {
		st.Server = cur.String()
	}
	st.Auto = o.autoSwitching(e)
	if o.tunName != "" {
		st.Mode, st.TUN = "tun", o.tunName
		st.AppRevision, st.AppCount, st.BlockedApps = e.apps.Revision(), len(e.apps), e.blockedApps
		st.Via, _ = netif.Physical(o.tunName)
	} else if iface, note := e.outboundInterface(); note != "" {
		st.Note = note
	} else {
		st.Via = iface
	}
	return st
}

func writeRunStatus(dir string, st runStatus) {
	data, _ := json.MarshalIndent(st, "", "  ")
	perm := os.FileMode(0o600)
	if os.Geteuid() == 0 {
		// Readable by the user; it says no more than "ip route" does.
		perm = 0o644
		if !systemRunDirOK() {
			return
		}
	}
	_ = config.WriteFileAtomic(statusPath(dir), append(data, '\n'), perm)
}

// removeRunStatus deletes status.json if it's this process's.
func removeRunStatus(dir string) {
	if st, ok := readRunStatus(dir); ok && st.PID == os.Getpid() {
		_ = os.Remove(statusPath(dir))
	}
}

// readRunStatus returns the status of a live proxy-router process: one
// running as root (the TUN service), or else the user's.
func readRunStatus(dir string) (runStatus, bool) {
	st, live, _ := checkedRunStatus(dir)
	return st, live
}

// An unreadable status is different from a disconnected session for the
// updater. Other callers can still display whatever status is available.
func checkedRunStatus(dir string) (runStatus, bool, error) {
	st, live, systemErr := parseRunStatus(os.ReadFile(filepath.Join(systemRunDir(), "status.json")))
	if live {
		return st, true, nil
	}
	st, live, err := parseRunStatus(config.ReadUserFile(dir, "status.json"))
	return st, live, errors.Join(systemErr, err)
}

func parseRunStatus(data []byte, err error) (runStatus, bool, error) {
	var st runStatus
	if errors.Is(err, os.ErrNotExist) {
		return st, false, nil
	}
	if err != nil {
		return st, false, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, false, err
	}
	if st.PID <= 0 {
		return st, false, errors.New("invalid routing process ID")
	}
	return st, st.PID == os.Getpid() || service.Alive(st.PID), nil
}

// waitForUplink checks TUN mode's preconditions: a network connection, and
// no other VPN holding the default route. The service waits them out (both
// are normal right after boot or login); in the foreground they're errors.
// stop is true when interrupted while waiting.
func waitForUplink(ctx context.Context, dir string, o runOptions) (stop bool, err error) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	shown := ""
	for {
		reason := ""
		if d, _ := netif.Detect(); d.Tunnel != "" && !o.force {
			if !o.service {
				return false, fmt.Errorf(`another VPN (%s) owns the default route, e.g. Happ, Hiddify or a WireGuard tunnel.
Two VPNs that both capture all traffic break each other's routing and DNS.
Disconnect it first (closing its window isn't enough; on macOS "scutil --nc list"
shows what's connected), or pass --force to start anyway`, d.Tunnel)
			}
			reason = fmt.Sprintf("another VPN (%s) owns the default route; disconnect it", d.Tunnel)
		} else if _, err := netif.Physical(""); err != nil {
			if !o.service {
				return false, err
			}
			reason = "no network connection"
		}
		if reason == "" {
			return false, nil
		}
		if reason != shown {
			shown = reason
			fmt.Printf("%s waiting: %s\n", time.Now().Format(time.TimeOnly), reason)
			writeRunStatus(dir, runStatus{
				PID: os.Getpid(), Version: version(), Started: processStart, Service: o.service,
				State: "waiting", Waiting: reason, Mode: "tun",
			})
		}
		select {
		case <-ctx.Done():
			return true, nil
		case <-sigs:
			return true, nil
		case <-time.After(3 * time.Second):
		}
	}
}

package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/xtls/xray-core/core"

	"github.com/knocking4thcylinder/proxy-router/internal/engine"
	"github.com/knocking4thcylinder/proxy-router/internal/safetext"
	"github.com/knocking4thcylinder/proxy-router/internal/tun"
)

const (
	tunCheckInterval = 15 * time.Second
	tunConfirmDelay  = 3 * time.Second
)

// The TUN depends on the default route, which can differ from the selected
// server. A direct or deliberately blocked default has no proxy to check.
type tunCheck struct {
	route, url string
	timeout    time.Duration
}

// Only sanitized diagnostics may be copied to the public status file.
type tunProbeError string

func (e tunProbeError) Error() string { return string(e) }

func newTUNCheck(e *env, o runOptions, route string) tunCheck {
	switch route {
	case "direct", "block":
		return tunCheck{}
	case "proxy":
		if override, _ := o.serverOverride(e); override != nil {
			route = override.String()
		} else if cur, ok := e.state.Current(); ok {
			route = cur.String()
		}
	}
	timeout := e.cfg.Ping.Timeout.D()
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return tunCheck{safetext.Clean(route, 80), e.cfg.Ping.URL, min(timeout, 10*time.Second)}
}

// status.json is readable by other users. Never publish raw transport
// errors, which may contain a private URL or proxy credentials.
func (c tunCheck) probe(ctx context.Context, inst *core.Instance) string {
	u, err := url.Parse(c.url)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "Invalid ping.url in config.yaml"
	}
	err = engine.PingTUNDefault(ctx, inst, c.url, c.timeout)
	if err == nil {
		return ""
	}
	reason := "connection failed"
	var dnsError *net.DNSError
	var certError *tls.CertificateVerificationError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	case errors.As(err, &dnsError):
		reason = "DNS lookup failed"
	case errors.As(err, &certError):
		reason = "TLS certificate check failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		reason = "connection refused"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		reason = "connection closed"
	case strings.HasPrefix(err.Error(), "HTTP ") && len(err.Error()) >= 8:
		// The HTTP reason phrase is supplied by the remote server.
		reason = err.Error()[:8]
	}
	return fmt.Sprintf("%s could not reach %s (%s)", c.route, safetext.Clean(u.Hostname(), 64), reason)
}

// Check before handing off to a new service or an elevated Windows worker.
// The worker repeats the check with the exact config it is about to start.
func preflightTUNStart(ctx context.Context, rules, server string) error {
	e, xc, _, err := buildCurrentNotes(runOptions{rules: rules, server: server, tunName: "prtun-check"})
	if err != nil {
		return err
	}
	return e.tunCheck.preflight(ctx, xc)
}

// Run the same outbounds, DNS, binding, marks and routing as the real TUN,
// without creating a device or binding any of the user's listening ports.
func (c tunCheck) preflight(ctx context.Context, xc map[string]any) error {
	if c.route == "" {
		return nil
	}
	restore, err := tun.PrepareProbe()
	if err != nil {
		return fmt.Errorf("TUN start blocked: cannot prepare the physical interface: %w", err)
	}
	defer restore()
	return c.checkConfig(ctx, xc)
}

func (c tunCheck) checkConfig(ctx context.Context, xc map[string]any) error {
	probe := silenceValidate(xc)
	delete(probe, "inbounds")
	inst, err := engine.Start(probe)
	if err != nil {
		return fmt.Errorf("TUN proxy check: %w", err)
	}
	defer inst.Close()
	problem := c.probe(ctx, inst)
	// A cold balancer initially falls back to its first member. Give
	// Xray's concurrent pool checks a chance to find a working member.
	if problem != "" && xc["burstObservatory"] != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			problem = c.probe(ctx, inst)
		}
	}
	if problem != "" {
		return tunProbeError(fmt.Sprintf("TUN start blocked: %s. Check ping.url or run \"proxy-router ping\" and choose a working server", problem))
	}
	return ctx.Err()
}

// A failed start must not turn into a delayed connection while the user
// is troubleshooting. Keep only the status alive until stop or a new
// start replaces this process. Exiting with an error would make both
// systemd and launchd automatically retry.
func holdBlockedTUN(ctx context.Context, dir string, err error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A reload signal must not trigger an automatic service restart.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	fmt.Fprintln(os.Stderr, err)
	message := "TUN start blocked. Check the configuration and run \"proxy-router logs\" for details."
	var problem tunProbeError
	if errors.As(err, &problem) {
		message = problem.Error()
	}
	writeRunStatus(dir, runStatus{PID: os.Getpid(), Version: version(), Started: processStart, Service: true,
		State: "blocked", Mode: "tun", ProxyError: message})
	<-ctx.Done()
}

// A monitor belongs to one instance. Replacing its channel on reload
// prevents late results from an old server changing the new one's status.
type tunMonitor struct {
	events <-chan string
	cancel context.CancelFunc
}

func (m *tunMonitor) stop() {
	if m.cancel != nil {
		m.cancel()
		*m = tunMonitor{}
	}
}

func (m *tunMonitor) start(ctx context.Context, c tunCheck, inst *core.Instance, delay time.Duration, down bool) {
	m.stop()
	if c.route == "" {
		return
	}
	ctx, m.cancel = context.WithCancel(ctx)
	m.events = watchTUN(ctx, func(ctx context.Context) string {
		return c.probe(ctx, inst)
	}, delay, down)
}

func watchTUN(ctx context.Context, probe func(context.Context) string, delay time.Duration, down bool) <-chan string {
	events := make(chan string)
	go func() {
		failed := down
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			problem := probe(ctx)
			delay = tunCheckInterval
			if problem != "" && !failed {
				failed = true
				delay = tunConfirmDelay
				continue
			}
			failed = problem != ""
			if failed == down {
				continue
			}
			down = failed
			select {
			case events <- problem:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}

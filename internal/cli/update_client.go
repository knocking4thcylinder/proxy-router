package cli

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
	"github.com/knocking4thcylinder/proxy-router/internal/update"
)

// TUN captures ordinary HTTP requests, including DNS. In proxy-only mode
// opt the updater into the running router explicitly. A dead listener must
// fail the request, even when NO_PROXY would otherwise allow a direct dial.
func updateClient(dir string) (*update.Client, error) {
	st, live, err := checkedRunStatus(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot determine update route: %w", err)
	}
	if !live {
		// During startup, or with a different --dir, the service can be
		// running before we see its listeners. Don't guess a direct route.
		user, system, err := targets()
		if err != nil {
			return nil, err
		}
		for _, t := range []service.Target{system, user} {
			status, err := service.Query(t)
			if errors.Is(err, service.ErrUnsupported) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("cannot determine update route: %w", err)
			}
			if status.Running {
				return nil, fmt.Errorf("waiting for %s to report its routing status", t)
			}
		}
		return update.NewClient(), nil
	}
	if st.State != "running" {
		return nil, errors.New("waiting for routing to start before checking for updates")
	}
	if st.Mode == "tun" {
		return update.NewClient(), nil
	}
	if os.Geteuid() == 0 {
		return nil, errors.New("run the update as your user to use the local proxy")
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, err
	}
	if st.HTTP != cfg.Listen.HTTP || st.Socks != cfg.Listen.Socks {
		return nil, errors.New("proxy listeners are changing, retry the update after routing reloads")
	}
	return proxyUpdateClient(cfg)
}

func proxyUpdateClient(cfg *config.Config) (*update.Client, error) {
	for _, listener := range []struct{ scheme, addr string }{
		{"http", cfg.Listen.HTTP}, {"socks5", cfg.Listen.Socks},
	} {
		host, port, err := net.SplitHostPort(listener.addr)
		if err != nil {
			continue
		}
		switch host {
		case "", "0.0.0.0", "localhost":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		}
		if !net.ParseIP(host).IsLoopback() {
			continue
		}
		proxy := &url.URL{Scheme: listener.scheme, Host: net.JoinHostPort(host, port)}
		if cfg.Listen.User != "" {
			proxy.User = url.UserPassword(cfg.Listen.User, cfg.Listen.Password)
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(proxy)
		return &update.Client{HTTP: &http.Client{Transport: transport, Timeout: 10 * time.Minute}}, nil
	}
	return nil, errors.New("no local HTTP or SOCKS listener available for the update")
}

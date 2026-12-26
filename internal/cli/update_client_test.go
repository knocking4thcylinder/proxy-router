package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

func TestUpdateRequiresReadableRoutingStatus(t *testing.T) {
	for _, invalid := range []string{"", "{", "{}", `{"pid":-1}`} {
		if _, _, err := parseRunStatus([]byte(invalid), nil); err == nil {
			t.Errorf("treated malformed status %q as disconnected", invalid)
		}
	}
	if _, _, err := parseRunStatus(nil, os.ErrPermission); err == nil {
		t.Error("treated unreadable status as disconnected")
	}
	if _, live, err := parseRunStatus(nil, os.ErrNotExist); live || err != nil {
		t.Errorf("missing status: live=%v err=%v", live, err)
	}
}

func TestUpdateUsesRunningProxyWithoutDirectRetry(t *testing.T) {
	var direct, proxied atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		direct.Add(1)
		fmt.Fprint(w, `{"tag_name":"v9.9.9"}`)
	}))
	defer origin.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		if !r.URL.IsAbs() || r.Header.Get("Proxy-Authorization") == "" {
			t.Error("expected authenticated forward proxy request")
		}
		fmt.Fprint(w, `{"tag_name":"v1.2.3"}`)
	}))
	defer proxy.Close()
	cfg := &config.Config{}
	cfg.Listen.HTTP = strings.TrimPrefix(proxy.URL, "http://")
	cfg.Listen.User, cfg.Listen.Password = "test", "example"
	client, err := proxyUpdateClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	client.API = origin.URL
	release, err := client.Latest(t.Context())
	if err != nil || release.Version() != "v1.2.3" {
		t.Fatalf("release %v: %v", release, err)
	}
	proxy.Close()
	if _, err := client.Latest(t.Context()); err == nil {
		t.Fatal("retried without the proxy")
	}
	if direct.Load() != 0 || proxied.Load() != 1 {
		t.Fatalf("direct %d, proxied %d", direct.Load(), proxied.Load())
	}
}

func TestUpdateLocalListeners(t *testing.T) {
	for _, tc := range []struct{ http, socks, want string }{
		{":10809", "", "http://127.0.0.1:10809"},
		{"", "[::]:10808", "socks5://[::1]:10808"},
		{"192.0.2.1:8080", "127.0.0.1:10808", "socks5://127.0.0.1:10808"},
		{"external.example:80", "", ""},
		{"", "", ""},
	} {
		cfg := &config.Config{}
		cfg.Listen.HTTP, cfg.Listen.Socks = tc.http, tc.socks
		client, err := proxyUpdateClient(cfg)
		if tc.want == "" {
			if err == nil {
				t.Error("accepted unavailable or non-local listener")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		u, err := client.HTTP.Transport.(*http.Transport).Proxy(&http.Request{})
		if err != nil || u.String() != tc.want {
			t.Errorf("proxy %v, %v, want %s", u, err, tc.want)
		}
	}
}

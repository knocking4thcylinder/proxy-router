package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestTUNPreflight(t *testing.T) {
	var direct, proxied atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		direct.Add(1)
		w.WriteHeader(204)
	}))
	defer site.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		w.WriteHeader(403)
	}))
	defer bad.Close()
	cfg, _ := config.Load(t.TempDir())
	cfg.Ping.URL = site.URL + "/token?secret=hidden"
	cfg.Ping.Timeout = config.Duration(time.Second)
	server, err := share.ParseLink(bad.URL + "#Offline")
	if err != nil {
		t.Fatal(err)
	}
	state := &config.State{Manual: []*share.Server{server}}
	state.Select(state.Entries()[0])
	e := &env{cfg: cfg, state: state}
	check := newTUNCheck(e, runOptions{}, "proxy")
	// The site itself is always reachable directly. It must not be used
	// to approve the proxy through this ordinary bypass rule.
	rules := &config.Rules{Default: "proxy", DomainStrategy: "AsIs", Rules: []config.Rule{{IP: config.StringList{"127.0.0.1"}, Outbound: "direct"}}}
	xc, _, err := engine.Build(engine.Plan{Config: cfg, State: state, Rules: rules, TUNName: "testtun0"})
	if err != nil {
		t.Fatal(err)
	}
	err = check.checkConfig(t.Context(), xc)
	if err == nil || !strings.Contains(err.Error(), "Offline") || !strings.Contains(err.Error(), "proxy-router ping") || strings.Contains(err.Error(), "hidden") {
		t.Fatalf("want actionable, sanitized rejection, got %v", err)
	}
	if proxied.Load() == 0 || direct.Load() != 0 {
		t.Fatalf("proxy %d direct %d", proxied.Load(), direct.Load())
	}
	if xc["inbounds"] == nil {
		t.Fatal("preflight mutated the live config")
	}
	// Stand in for a healthy server without creating a TUN or listeners.
	xc["outbounds"].([]map[string]any)[0] = map[string]any{"tag": "proxy", "protocol": "freedom"}
	if err := check.checkConfig(t.Context(), xc); err != nil || direct.Load() != 1 {
		t.Fatalf("retry failed: %v, hits %d", err, direct.Load())
	}
	for _, def := range []string{"direct", "block"} {
		c := newTUNCheck(e, runOptions{}, def)
		if c.route != "" || c.preflight(t.Context(), nil) != nil {
			t.Errorf("unneeded probe for %s", def)
		}
	}
}

func TestTUNPreflightUsesConfiguredDefault(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, err := share.ParseLink("http://127.0.0.1:8080#Paris")
	if err != nil {
		t.Fatal(err)
	}
	state := &config.State{Manual: []*share.Server{server}}
	for _, tc := range []struct{ route, key string }{
		{"server:Paris", "outboundTag"}, {"pool:all", "balancerTag"},
	} {
		rules := &config.Rules{
			Default: tc.route, DomainStrategy: "AsIs",
			Pools: map[string]config.PoolSpec{"all": {Servers: config.StringList{"*"}}},
		}
		xc, _, err := engine.Build(engine.Plan{Config: cfg, State: state, Rules: rules, TUNName: "testtun0"})
		if err != nil {
			t.Fatal(err)
		}
		// The first two rules handle DNS. The probe must precede all
		// system and user routes, including direct routes.
		probe := xc["routing"].(map[string]any)["rules"].([]map[string]any)[2]
		if probe[tc.key] != tc.route || probe["inboundTag"] == nil {
			t.Errorf("default %q has probe rule %v", tc.route, probe)
		}
	}
}

func TestWatchTUN(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var result string
		var calls int
		events := watchTUN(ctx, func(context.Context) string { calls++; return result }, tunCheckInterval, false)
		step := func(delay time.Duration, want string) {
			t.Helper()
			prev := calls
			time.Sleep(delay)
			synctest.Wait()
			if calls != prev+1 {
				t.Fatalf("calls %d, want %d", calls, prev+1)
			}
			got := "no event"
			select {
			case got = <-events:
			default:
			}
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
			synctest.Wait()
		}
		result = "timeout"
		step(tunCheckInterval, "no event")
		result = ""
		step(tunConfirmDelay, "no event")
		result = "timeout"
		step(tunCheckInterval, "no event")
		step(tunConfirmDelay, "timeout")
		result = "connection closed"
		step(tunCheckInterval, "no event")
		result = ""
		step(tunCheckInterval, "")
		step(tunCheckInterval, "no event")
		cancel()
		synctest.Wait()
	})
}

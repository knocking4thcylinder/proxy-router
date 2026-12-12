package engine

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/extension"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/subscription"
)

func TestPoolProbeCadence(t *testing.T) {
	for _, tc := range []struct {
		provider string
		local    time.Duration
		want     string
	}{
		{"1h", 0, "30s"},
		{"10s", 0, "10s"},
		{"1h", time.Minute, "1m0s"},
	} {
		pc := poolProbe(config.PoolProbe{Interval: config.Duration(tc.local)}, []map[string]any{
			{"interval": tc.provider, "sampling": 1, "httpMethod": "HEAD"},
		})
		if pc["interval"] != tc.want || pc["sampling"] != 1 || pc["httpMethod"] != "HEAD" {
			t.Errorf("%+v: got %v", tc, pc)
		}
	}
}

func TestPoolWatchFiltersAndCoalesces(t *testing.T) {
	calls := make(chan []string, 2)
	release := make(chan struct{})
	defer close(release)
	pool := &poolWatch{members: []string{"proxy~a", "proxy~b"}, check: func(tags []string) {
		calls <- tags
		<-release
	}}
	w := &Watcher{tag: "proxy", pool: pool}
	monitor := func(in, out string) func(Trouble) {
		ctx := session.ContextWithOutbounds(t.Context(), []*session.Outbound{{Tag: out}})
		if in != "" {
			ctx = session.ContextWithInbound(ctx, &session.Inbound{Tag: in})
		}
		_, report := w.monitor(ctx)
		return report
	}
	if monitor("", "proxy~a") != nil || monitor("tun", "direct") != nil ||
		monitor("socks", "proxy~ab") != nil || monitor("http", "pool:other~a") != nil {
		t.Fatal("probe or unrelated traffic can trigger a recheck")
	}
	for _, in := range []string{"tun", "http", "socks"} {
		if monitor(in, "proxy~b") == nil {
			t.Fatalf("missed %s traffic", in)
		}
	}
	report := monitor("tun", "proxy~a")
	for range 100 {
		report(Trouble{Kind: "dial"})
	}
	select {
	case tags := <-calls:
		if !slices.Equal(tags, pool.members) {
			t.Fatalf("rechecked %v", tags)
		}
	case <-time.After(time.Second):
		t.Fatal("no recheck")
	}
	w.WatchPool(nil)
	report(Trouble{Kind: "stall"})
	select {
	case <-calls:
		t.Fatal("repeated check")
	case <-time.After(20 * time.Millisecond):
	}
}

// A local TCP relay makes a member reachable or unreachable without
// restarting Xray or changing any routes.
func poolRelay(t *testing.T, dest int, up *atomic.Bool) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if !up.Load() {
				c.(*net.TCPConn).SetLinger(0)
				c.Close()
				continue
			}
			go func() {
				defer c.Close()
				s, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", dest))
				if err != nil {
					return
				}
				defer s.Close()
				go func() { io.Copy(s, c); s.Close() }()
				io.Copy(c, s)
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// The sole responsive member at startup stops working. A backup that
// failed its initial probe needs to be reconsidered before the next tick.
func TestPoolRecheckAfterFailure(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	defer site.Close()
	port := freePort(t, false)
	startServer(t, map[string]any{"protocol": "vless", "port": port, "settings": map[string]any{
		"clients": []any{map[string]any{"id": testUUID}}, "decryption": "none"}})
	var primary, spare atomic.Bool
	primary.Store(true)
	a, b := poolRelay(t, port, &primary), poolRelay(t, port, &spare)
	dir := t.TempDir()
	cfg, _ := config.Load(dir)
	cfg.Listen.Socks = fmt.Sprintf("127.0.0.1:%d", freePort(t, false))
	cfg.Listen.HTTP = ""
	cfg.LogLevel = "none"
	st, _ := config.LoadState(dir)
	st.Manual = subscription.Decode([]byte(providerAuto(a, b))).Servers
	st.Select(st.Entries()[0])
	st.Manual[0].Pool.Strategy = nil // leastPing
	st.Manual[0].Pool.Probe = []byte(`{"interval":"1h","timeout":"1s","sampling":1}`)
	rules := writeRules(t, "default: proxy\ndomain_strategy: AsIs\npool_probe:\n  interval: 1h\n")
	xc, _, err := Build(Plan{Config: cfg, Rules: rules, State: st})
	if err != nil {
		t.Fatal(err)
	}
	xc["burstObservatory"].(map[string]any)["pingConfig"].(map[string]any)["destination"] = site.URL
	w := WatchOutbound("proxy")
	inst, err := Start(xc)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	w.WatchPool(inst)
	defer w.WatchPool(nil)
	obs := inst.GetFeature(extension.ObservatoryType()).(extension.BurstObservatory)
	waitFor := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		for {
			msg, err := obs.GetObservation(ctx)
			if err != nil {
				t.Fatal(err)
			}
			status := msg.(*observatory.ObservationResult).Status
			var alive []string
			for _, s := range status {
				if s.Alive {
					alive = append(alive, s.OutboundTag)
				}
			}
			if len(status) == 2 && slices.Equal(alive, []string{want}) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("want only %s healthy, got %v", want, status)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	proxyURL, _ := url.Parse("socks5h://" + cfg.Listen.Socks)
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}}
	fetch := func() bool {
		resp, err := client.Get(site.URL)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return err == nil && string(body) == "ok"
	}
	waitFor("proxy~bridge")
	if !fetch() {
		t.Fatal("initial request failed")
	}
	spare.Store(true)
	primary.Store(false)
	fetch() // an existing request may fail; only new requests should move
	waitFor("proxy~bridge-2")
	if !fetch() {
		t.Fatal("request did not recover through backup")
	}
}

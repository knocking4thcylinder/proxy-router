package engine

import (
	"slices"
	"testing"

	xtun "github.com/xtls/xray-core/proxy/tun"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/tun"
)

func TestWindowsTunnelConfig(t *testing.T) {
	for _, ipv6 := range []bool{false, true} {
		for _, kill := range []bool{false, true} {
			settings := config.TUN{IPv6: ipv6, KillSwitch: kill}
			cfg := deviceConfig("prtun0", settings, "windows")
			filters, err := xtun.ExpandWfpBlockLeak(cfg.AutoSystemWfpBlockLeak)
			if err != nil || !xtun.BlocksSystemDNS(filters) || !slices.Equal(cfg.DNS, []string{tun.DNSServer}) {
				t.Fatalf("DNS: %v, %v", cfg, err)
			}
			if slices.Contains(filters, "allexceptlan") != kill || slices.Contains(filters, "[::/0]:allexceptlan") != (!ipv6 && !kill) {
				t.Fatal(filters)
			}
			want := []string{"0.0.0.0/1", "128.0.0.0/1"}
			if ipv6 {
				want = append(want, "::/1", "8000::/1")
			}
			if !slices.Equal(cfg.AutoSystemRoutingTable, want) {
				t.Fatal(cfg)
			}
			if unix := deviceConfig("prtun0", settings, "linux"); len(unix.AutoSystemRoutingTable) != 0 || len(unix.AutoSystemWfpBlockLeak) != 0 {
				t.Fatal(unix)
			}
		}
	}
}

func TestWindowsTunnelConfigLoopback(t *testing.T) {
	for _, tc := range []struct {
		settings map[string]any
		local    bool
	}{
		{map[string]any{"address": "127.0.0.1"}, true},
		{map[string]any{"servers": []any{map[string]any{"address": "::1"}}}, true},
		{map[string]any{"vnext": []any{map[string]any{"address": "192.0.2.1"}}}, false},
		{map[string]any{"address": "localhost.example"}, false},
		{map[string]any{"servers": []any{map[string]any{"address": "127.0.0.1"}, map[string]any{"address": "192.0.2.1"}}}, false},
		{nil, false},
	} {
		if got := loopbackServer(map[string]any{"settings": tc.settings}); got != tc.local {
			t.Fatalf("loopbackServer(%v) = %v", tc.settings, got)
		}
	}
}

package engine

import (
	"errors"
	"net"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/transport/internet"
)

// Use the port Xray actually bound as the app's port, so the collision is
// deterministic without configuring a TUN device or sending any traffic.
func TestAvoidTunUDPPort(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1"} {
		t.Run(ip, func(t *testing.T) {
			dest := xnet.UDPDestination(xnet.ParseAddress(ip), 443)
			dialer := new(internet.DefaultSystemDialer)
			dial := func() (net.Conn, error) { return dialer.Dial(t.Context(), nil, dest, nil) }
			first, err := dial()
			if err != nil {
				if ip == "::1" {
					t.Skipf("IPv6 unavailable: %v", err)
				}
				t.Fatal(err)
			}
			defer first.Close()
			port := first.LocalAddr().(*net.UDPAddr).Port
			in := &session.Inbound{Name: "tun", Source: xnet.UDPDestination(xnet.ParseAddress(ip), xnet.Port(port))}
			ctx := session.ContextWithInbound(t.Context(), in)
			next, err := avoidTunUDPPort(ctx, first, func() (net.Conn, error) {
				if err := first.SetDeadline(time.Time{}); err != nil {
					t.Fatal("released the colliding port before retry", err)
				}
				return dial()
			})
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if next.LocalAddr().(*net.UDPAddr).Port == port {
				t.Fatal("reused the TUN source port")
			}
			if !errors.Is(first.SetDeadline(time.Time{}), net.ErrClosed) {
				t.Fatal("colliding socket left open")
			}
		})
	}
}

func TestAvoidTunUDPPortScopeAndFailure(t *testing.T) {
	for _, tc := range []struct {
		name, bind, inbound      string
		network                  xnet.Network
		differentPort, wantRetry bool
	}{
		{"no inbound", "0.0.0.0", "", xnet.Network_UDP, false, false},
		{"proxy", "0.0.0.0", "socks", xnet.Network_UDP, false, false},
		{"TCP source", "0.0.0.0", "tun", xnet.Network_TCP, false, false},
		{"specific address", "127.0.0.1", "tun", xnet.Network_UDP, false, false},
		{"different port", "0.0.0.0", "tun", xnet.Network_UDP, true, false},
		{"retry fails", "0.0.0.0", "tun", xnet.Network_UDP, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(tc.bind)})
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close()
			port := xnet.Port(first.LocalAddr().(*net.UDPAddr).Port)
			if tc.differentPort {
				port = port%65535 + 1
			}
			ctx := t.Context()
			if tc.inbound != "" {
				ctx = session.ContextWithInbound(ctx, &session.Inbound{Name: tc.inbound,
					Source: xnet.Destination{Network: tc.network, Port: port}})
			}
			failed := errors.New("bind failed")
			got, err := avoidTunUDPPort(ctx, first, func() (net.Conn, error) { return nil, failed })
			if tc.wantRetry {
				if got != nil || err != failed || !errors.Is(first.SetDeadline(time.Time{}), net.ErrClosed) {
					t.Fatal("failed retry must close the original socket and return the bind error")
				}
			} else if err != nil || got != first || first.SetDeadline(time.Time{}) != nil {
				t.Fatal("expected original socket to be kept open")
			}
		})
	}
}

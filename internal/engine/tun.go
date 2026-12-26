package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"runtime"
	"sync"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	xinbound "github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/proxy"
	xtun "github.com/xtls/xray-core/proxy/tun"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/tun"
)

// TUNDevice owns the device and IP stack for the lifetime of the service.
// Only the connection handler belongs to the reloadable Xray instance.
// Sending each socket straight to Xray's TUN handler preserves its original
// source address and port for process rules, including after a reload.
type TUNDevice struct {
	device xtun.Tun
	stack  xtun.Stack

	mu      sync.RWMutex
	owner   xinbound.Handler
	handler xtun.ConnectionHandler
}

func deviceConfig(name string, settings config.TUN, platform string) *xtun.Config {
	mtu := settings.MTU
	if mtu == 0 {
		mtu = 1500
	}
	cfg := &xtun.Config{Name: name, MTU: uint32(mtu)}
	if platform == "windows" {
		cfg.Desc = "Proxy Router"
		cfg.Gateway = []string{"198.18.0.1/32"}
		cfg.DNS = []string{tun.DNSServer}
		cfg.AutoSystemRoutingTable = []string{"0.0.0.0/1", "128.0.0.0/1"}
		cfg.AutoSystemWfpBlockLeak = []string{"dns", "misconfigtun"}
		if settings.IPv6 {
			cfg.Gateway = append(cfg.Gateway, "fd00:7072::1/128")
			cfg.AutoSystemRoutingTable = append(cfg.AutoSystemRoutingTable, "::/1", "8000::/1")
		} else if !settings.KillSwitch {
			cfg.AutoSystemWfpBlockLeak = append(cfg.AutoSystemWfpBlockLeak, "[::/0]:allexceptlan")
		}
		if settings.KillSwitch {
			cfg.AutoSystemWfpBlockLeak = append(cfg.AutoSystemWfpBlockLeak, "allexceptlan")
		}
	}
	return cfg
}

func OpenTUN(name string, settings config.TUN) (*TUNDevice, error) {
	cfg := deviceConfig(name, settings, runtime.GOOS)
	dev, err := xtun.NewTun(cfg)
	if err != nil {
		return nil, err
	}
	d := &TUNDevice{device: dev}
	d.stack, err = xtun.NewStack(context.Background(), xtun.StackOptions{Tun: dev, MTU: cfg.MTU}, d)
	if err == nil {
		err = d.stack.Start()
	}
	if err == nil {
		err = dev.Start()
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *TUNDevice) HandleConnection(conn net.Conn, dest xnet.Destination) {
	d.mu.RLock()
	h := d.handler
	d.mu.RUnlock()
	if h == nil {
		// Between configurations there is no route, including no direct fallback.
		conn.Close()
		return
	}
	h.HandleConnection(conn, dest)
}

// Start creates the normal Xray TUN inbound without calling its Start,
// which would open a second device. All other inbounds start normally.
func (d *TUNDevice) Start(cfg map[string]any) (_ *core.Instance, err error) {
	defer recoverXray(&err)
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	startMu.Lock()
	defer startMu.Unlock()
	pb, err := core.LoadConfig("json", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var tun *core.InboundHandlerConfig
	for i, in := range pb.Inbound {
		if in.Tag == "tun" {
			tun = in
			pb.Inbound = append(pb.Inbound[:i], pb.Inbound[i+1:]...)
			break
		}
	}
	if tun == nil {
		return nil, errors.New("missing TUN inbound")
	}
	processes, err := prepareProcessRules(pb)
	if err != nil {
		return nil, err
	}
	inst, err := core.New(pb)
	if err != nil {
		return nil, err
	}
	attached := false
	var owner xinbound.Handler
	defer func() {
		if !attached {
			if owner != nil {
				owner.Close()
			}
			inst.Close()
		}
	}()
	if err := installProcessRouter(inst, processes); err != nil {
		return nil, err
	}
	raw, err := core.CreateObject(inst, tun)
	if err != nil {
		return nil, err
	}
	owner, ok := raw.(xinbound.Handler)
	getter, hasProxy := raw.(proxy.GetInbound)
	if !ok || !hasProxy {
		return nil, fmt.Errorf("unexpected TUN inbound %T", raw)
	}
	h, ok := getter.GetInbound().(xtun.ConnectionHandler)
	if !ok {
		return nil, fmt.Errorf("unexpected TUN handler %T", getter.GetInbound())
	}
	if err = inst.Start(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.owner, d.handler = owner, h
	d.mu.Unlock()
	attached = true
	return inst, nil
}

// Detach cancels connections using the old dispatcher before it is closed.
func (d *TUNDevice) Detach() {
	d.mu.Lock()
	owner := d.owner
	d.owner, d.handler = nil, nil
	d.mu.Unlock()
	if owner != nil {
		owner.Close()
	}
}

func (d *TUNDevice) Close() {
	d.Detach()
	if d.stack != nil {
		d.stack.Close()
	}
	d.device.Close()
}

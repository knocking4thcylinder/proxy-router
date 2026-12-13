package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

func TestListenNeedsLoginBeyondLoopback(t *testing.T) {
	build := func(socks, user, pass string, open bool) (map[string]any, error) {
		cfg, _ := config.Load(t.TempDir())
		cfg.Listen.Socks, cfg.Listen.HTTP = socks, ""
		cfg.Listen.User, cfg.Listen.Password, cfg.Listen.AllowOpen = user, pass, open
		xc, _, err := Build(Plan{Config: cfg, Rules: writeRules(t, "default: direct\n"), State: testState(t)})
		if err != nil {
			return nil, err
		}
		return xc["inbounds"].([]map[string]any)[0], nil
	}
	in, err := build(":10808", "", "", false)
	if err != nil || in["listen"] != "127.0.0.1" {
		t.Errorf("empty host must mean loopback: %v %v", in, err)
	}
	for _, addr := range []string{"0.0.0.0:10808", "[::]:10808", "192.168.1.2:10808", "myhost:10808"} {
		if _, err := build(addr, "", "", false); err == nil {
			t.Errorf("%s without a login must be refused", addr)
		}
		if _, err := build(addr, "", "", true); err != nil {
			t.Errorf("%s with allow_open: %v", addr, err)
		}
	}
	if _, err := build("0.0.0.0:10808", "u", "", false); err == nil {
		t.Error("a user without a password must be refused")
	}
	in, err = build("0.0.0.0:10808", "u", "p", false)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(in["settings"]); !strings.Contains(s, "auth:password") || !strings.Contains(s, "pass:p") {
		t.Errorf("socks settings = %s", s)
	}
}

func TestTUNHasNoListeningPort(t *testing.T) {
	cfg, _ := config.Load(t.TempDir())
	cfg.Listen.Socks, cfg.Listen.HTTP = "", ""
	xc, _, err := Build(Plan{Config: cfg, Rules: writeRules(t, "default: direct\n"), State: testState(t), TUNName: "prtun0"})
	if err != nil {
		t.Fatal(err)
	}
	ins := xc["inbounds"].([]map[string]any)
	if len(ins) != 1 || ins[0]["protocol"] != "tun" || ins[0]["tag"] != "tun" || ins[0]["port"] != nil {
		t.Fatalf("unexpected TUN listener: %v", ins)
	}
	if err := Validate(xc); err != nil {
		t.Fatal(err)
	}
}

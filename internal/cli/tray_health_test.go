//go:build linux || (darwin && cgo)

package cli

import (
	"os"
	"os/user"
	"strings"
	"testing"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/service"
)

func TestTUNProxyAlerts(t *testing.T) {
	healthy := trayModel{connected: true, tun: true}
	outage := healthy
	outage.proxyError = "Paris timed out"
	if msg := outage.proxyAlert(healthy); !strings.Contains(msg, "Paris") || !strings.Contains(msg, "TUN is still on") {
		t.Fatal(msg)
	}
	changed := outage
	changed.proxyError = "Paris disconnected"
	if changed.proxyAlert(outage) != "" || healthy.proxyAlert(changed) != "" {
		t.Fatal("repeated outage alert")
	}
	blocked := trayModel{blocked: true, proxyError: "TUN start blocked"}
	if blocked.proxyAlert(healthy) != blocked.proxyError {
		t.Fatal("bad startup notification")
	}
}

func TestTUNBlockedAndOutageStatus(t *testing.T) {
	dir := completionFixture(t)
	if _, live := readRunStatus(dir); live || os.Geteuid() == 0 {
		t.Skip("requires isolated user status")
	}
	target := service.Target{Scope: service.User, User: &user.User{HomeDir: t.TempDir()}}
	controller := &tray{dir: dir, userT: target, sysT: target}
	st := runStatus{PID: os.Getpid(), Service: true, Started: time.Now(), State: "blocked", Mode: "tun", ProxyError: "TUN start blocked: test failed"}
	writeRunStatus(dir, st)
	m := controller.model()
	if m.connected || !m.blocked || m.icon != "alert" || m.proxyError != st.ProxyError {
		t.Fatalf("blocked start must allow retry: %+v", m)
	}
	if err := waitStarted(dir, target, st.Started); err == nil || err.Error() != st.ProxyError {
		t.Fatalf("startup result %v", err)
	}
	st.State, st.TUN, st.ProxyError = "running", "testtun", "test failed"
	writeRunStatus(dir, st)
	m = controller.model()
	if !m.connected || m.blocked || m.icon != "alert" || !strings.Contains(m.status, "TUN on") {
		t.Fatalf("outage must preserve disconnect action: %+v", m)
	}
	st.ProxyError = ""
	writeRunStatus(dir, st)
	m = controller.model()
	if !m.connected || m.icon != "on" || m.proxyError != "" {
		t.Fatalf("expected recovery: %+v", m)
	}
}

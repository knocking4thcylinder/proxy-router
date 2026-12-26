package engine

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

// Run the kernel TUN test in a disposable network namespace. The parent
// never creates devices or changes routes, even when run as root.
func TestSingleTUNAppRoutes(t *testing.T) {
	if os.Getenv("PR_TEST_TUN_NS") != "1" {
		if _, err := exec.LookPath("ip"); err != nil {
			t.Skip(err)
		}
		if out, err := exec.Command("unshare", "-Urn", "true").CombinedOutput(); err != nil {
			t.Skipf("user namespaces unavailable: %v %s", err, out)
		}
		if _, err := os.Stat("/dev/net/tun"); err != nil {
			t.Skip(err)
		}
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		// Run a private copy so the test can replace its own executable
		// without touching the parent test binary or the Go build cache.
		src, err := os.Open(exe)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		exe = filepath.Join(t.TempDir(), "test-app")
		dst, err := os.OpenFile(exe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(dst, src)
		if closeErr := dst.Close(); err != nil || closeErr != nil {
			t.Fatalf("copy: %v, close: %v", err, closeErr)
		}
		cmd := exec.Command("unshare", "-Urn", exe, "-test.run=^TestSingleTUNAppRoutes$", "-test.v", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), "PR_TEST_TUN_NS=1", "PR_TEST_TUN_COPY="+exe)
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) != 1 || ifaces[0].Name != "lo" || ifaces[0].Flags&net.FlagUp != 0 {
		t.Fatal("expected a fresh network namespace")
	}
	ip := func(args ...string) {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %s %v", args, out, err)
		}
	}
	ip("link", "set", "lo", "up")
	cfg, _ := config.Load(t.TempDir())
	cfg.Listen.HTTP, cfg.Listen.Socks = "", ""
	st := &config.State{}
	cert := newCert(t)
	for _, name := range []string{"A", "B", "Fallback"} {
		// All proxies receive the same destination IP. Return the identity
		// of the proxy that got the CONNECT inside the TLS connection.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "CONNECT" || r.Host != "203.0.113.8:443" {
				t.Errorf("unexpected request %s %s", r.Method, r.Host)
				return
			}
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			fmt.Fprint(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
			s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert.tlsCert}})
			if _, err := fmt.Fprintln(s, name); err != nil {
				t.Error(err)
			}
		}))
		defer srv.Close()
		server, err := share.ParseLink(srv.URL + "#" + name)
		if err != nil {
			t.Fatal(err)
		}
		st.Manual = append(st.Manual, server)
	}
	st.Select(st.Entries()[2])
	dev, err := OpenTUN("prtest0", cfg.TUN)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	ip("addr", "add", "198.18.0.1/32", "dev", "prtest0")
	// Route only clients bound to the TUN address through it. Direct
	// connections from the engine reach the TLS origin on loopback.
	ip("addr", "add", "203.0.113.8/32", "dev", "lo")
	ip("route", "add", "203.0.113.8/32", "dev", "prtest0", "src", "198.18.0.1", "table", "101")
	ip("rule", "add", "pref", "20", "lookup", "local")
	ip("rule", "del", "pref", "0", "lookup", "local")
	ip("rule", "add", "pref", "10", "from", "198.18.0.1/32", "lookup", "101")
	listener, err := net.Listen("tcp4", "203.0.113.8:443")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			s := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert.tlsCert}})
			fmt.Fprintln(s, "Direct")
			s.Close()
		}
	}()
	apps := config.AppRoutes{"Gemini": {Group: "manual", Server: "A"}, "YouTube": {Group: "manual", Server: "B"}}
	start := func() func() {
		rules, notes := apps.Apply(writeRules(t, "default: proxy\n"), st)
		if len(notes) != 0 {
			t.Fatal(notes)
		}
		xc, _, err := Build(Plan{Config: cfg, State: st, Rules: rules, TUNName: "prtest0"})
		if err != nil {
			t.Fatal(err)
		}

		inst, err := dev.Start(xc)
		if err != nil {
			t.Fatal(err)
		}
		return func() { dev.Detach(); inst.Close() }
	}
	check := func(t *testing.T, host, want string) {
		d := &net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP("198.18.0.1")}}
		c, err := tls.DialWithDialer(d, "tcp", "203.0.113.8:443", &tls.Config{
			ServerName: host, InsecureSkipVerify: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(line); got != want {
			t.Errorf("%s reached %q, want %q", host, got, want)
		}
	}
	apps["Telegram"] = config.AppRoute{Direct: true}
	stop := start()
	t.Run("concurrent", func(t *testing.T) {
		for host, want := range map[string]string{"gemini.google.com": "A", "www.youtube.com": "B", "r2.googlevideo.com": "B", "accounts.google.com": "Fallback", "t.me": "Direct"} {
			t.Run(host, func(t *testing.T) { t.Parallel(); check(t, host, want) })
		}
	})
	stop()
	// On reload, a process rule handles unrelated destinations and the
	// new service assignment takes precedence over that process rule.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	apps["Gemini"] = config.AppRoute{Group: "manual", Server: "B"}
	apps["test process"] = config.AppRoute{Group: "manual", Server: "A", Process: strings.TrimSuffix(filepath.Base(exe), ".exe")}
	stop = start()
	check(t, "gemini.google.com", "B")
	check(t, "accounts.google.com", "A")
	// New connections from the old process must still use A after a
	// replacement. No reload or process restart between the two dials.
	if exe != os.Getenv("PR_TEST_TUN_COPY") || filepath.Base(exe) != "test-app" {
		t.Fatal("expected a disposable executable")
	}
	if err := os.WriteFile(exe+".next", []byte("new build"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(exe+".next", exe); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink("/proc/self/exe"); err != nil || target != exe+" (deleted)" {
		t.Fatalf("unexpected executable after update: %s (%v)", target, err)
	}
	check(t, "accounts.google.com", "A")
	stop()
	apps["network"] = config.AppRoute{Direct: true, IP: "203.0.113.0/24"}
	stop = start()
	defer stop()
	check(t, "accounts.google.com", "Direct")
	check(t, "gemini.google.com", "B")
}

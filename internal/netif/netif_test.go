package netif

import "testing"

func TestPickBehindForeignTunnel(t *testing.T) {
	// Real `netstat -rn -f inet` output with Happ's TUN active.
	out := `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            link#88            UCSg               utun39
default            192.168.31.1       UGScIg                en0
default            link#78            UCSIg           bridge100      !
1.1.1.1            link#88            UHWIig             utun39
`
	d := pick(parseNetstat(out))
	if d.Tunnel != "utun39" || d.Physical != "en0" {
		t.Fatalf("got %+v", d)
	}
}

func TestPickNoTunnel(t *testing.T) {
	out := "default            192.168.1.1        UGScg                 en0\n"
	if d := pick(parseNetstat(out)); d != (Detection{}) {
		t.Fatalf("got %+v", d)
	}
}

func TestPickSplitRouteVPN(t *testing.T) {
	out := `default            192.168.1.1        UGScg                 en0
0/1                utun7              USc                 utun7
128.0/1            utun7              USc                 utun7
`
	d := pick(parseNetstat(out))
	if d.Tunnel != "utun7" || d.Physical != "en0" {
		t.Fatalf("got %+v", d)
	}
}

func TestDarwinScopedHostIsNotDefault(t *testing.T) {
	const host = "default 192.168.1.10 UGHSbI en0\n"
	table := "default 192.168.1.10 UGScg en0\n" + host + "0/1 utun99 UScg utun99\n"
	if got := scopedDefaults(parseNetstat(table), "en0"); len(got) != 0 {
		t.Fatalf("host route hid the missing scoped default: %v", got)
	}
	if r, ok := uplink(parseNetstat("default link#33 UCSg utun10\n"+host), ""); ok {
		t.Fatalf("host route selected as physical uplink: %+v", r)
	}
	table += "default 192.168.1.10 UGScIg en0\n"
	if got := scopedDefaults(parseNetstat(table), "en0"); len(got) != 1 || got[0] != "192.168.1.10" {
		t.Fatalf("expected just the real scoped default, got %v", got)
	}
}

func TestUplinkBehindExitNode(t *testing.T) {
	table := `default            link#33            UCSg               utun10
default            192.168.1.10       UGHSbI                en0
default            192.168.1.10       UGScIg                en0
0/1                utun99             UScg               utun99
`
	routes := parseNetstat(table)
	selected, ok := uplink(routes, "utun99")
	if !ok || !selected.Scoped || selected.Iface != "en0" || selected.Addr != "192.168.1.10" {
		t.Fatalf("expected the scoped physical default, got %+v", selected)
	}
	if _, ok := uplink(routes, "en0"); ok {
		t.Fatal("a tunnel cannot substitute for the excluded physical interface")
	}
}

func TestUplinkPrefersUnscopedRoutes(t *testing.T) {
	out := `default            192.168.31.1       UGScIg                en1
default            192.168.1.1        UGScg                 en0
0/1                utun99             UScg               utun99
default            fe80::1%en0        UGcg                  en0
`
	r, ok := uplink(parseNetstat(out), "utun99")
	if !ok || r.Iface != "en0" || r.Addr != "192.168.1.1" {
		t.Fatalf("got %+v %v", r, ok)
	}
}

func TestPickSkipsScopedRoutes(t *testing.T) {
	// macOS without IPv6 on en0: only the system utuns' scoped routes.
	out := `default                                 fe80::%utun0                    UGcIg               utun0
default                                 fe80::%utun1                    UGcIg               utun1
`
	if d := pick(parseNetstat(out)); d != (Detection{}) {
		t.Fatalf("got %+v", d)
	}
}

func TestPickIPv6SplitRoutes(t *testing.T) {
	out := `default                                 fe80::1%en0                     UGcg                  en0
::/1                                    utun7                           USc                 utun7
8000::/1                                utun7                           USc                 utun7
`
	if d := pick(parseNetstat(out)); d.Tunnel != "utun7" {
		t.Fatalf("got %+v", d)
	}
}

func TestScopedDefaults(t *testing.T) {
	out := `default            192.168.31.1       UGScIg                en0
default            192.168.1.1        UGScg                 en0
default            fe80::%utun1       UGcIg               utun1
0/1                utun99             USc                utun99
`
	if gws := scopedDefaults(parseNetstat(out), "en0"); len(gws) != 1 || gws[0] != "192.168.31.1" {
		t.Fatalf("got %v, want [192.168.31.1]", gws)
	}
	// It's a lookup, not an ownership claim: system utuns' scoped routes
	// show up too; the tun package decides which ones to touch.
	if gws := scopedDefaults(parseNetstat(out), "utun1"); len(gws) != 1 || gws[0] != "fe80::%utun1" {
		t.Fatalf("utun1's scoped route: got %v, want [fe80::%%utun1]", gws)
	}
}

func TestToolUsesSystemDirs(t *testing.T) {
	dir := t.TempDir()
	saved := systemDirs
	systemDirs = []string{dir}
	defer func() { systemDirs = saved }()
	t.Setenv("PATH", "/usr/bin:/bin")
	if p := Tool("sh"); p != "" {
		t.Fatalf("found %s outside the system directories", p)
	}
	if c := Command("sh"); c.Path != dir+"/sh" {
		t.Fatalf("path = %s", c.Path)
	}
}

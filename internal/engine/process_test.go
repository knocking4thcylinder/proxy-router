package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	routingsession "github.com/xtls/xray-core/features/routing/session"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

// Exercise the compiled Xray rules with simulated OS lookups, including
// the case where the old process has already exited when a UDP flow arrives.
func TestProcessUpdates(t *testing.T) {
	cfg, _ := config.Load(t.TempDir())
	st := testState(t)
	for _, tc := range []struct {
		os, match, exe, want string
	}{
		{"linux", "browser", "/usr/bin/browser (deleted)", "server:USA"},
		{"linux", "/opt/browser/bin/browser", "/opt/browser/bin/browser (deleted)", "server:USA"},
		{"linux", "browser", "/usr/bin/browser.old (deleted)", "server:USA"},
		{"linux", "/opt/browser/bin/browser", "/opt/browser/bin/browser.bak", "server:USA"},
		{"linux", "/opt/app/versions/abc/tool", "/opt/app/versions/def/tool", "server:USA"},
		{"linux", "/opt/app/versions/abc/", "/opt/app/versions/def/bin/tool", "server:USA"},
		{"linux", "/opt/app/versions/abc/tool", "/opt/other/versions/def/tool", "block"},
		{"linux", "browser", "/usr/bin/other", "direct"},
		{"linux", "browser", "", "block"},
		{"windows", "Editor.exe", "C:/Editor/app-2.0/EDITOR.EXE", "server:USA"},
		{"windows", "Editor.exe", "C:/Editor/Editor.exe.old-123", "server:USA"},
		{"windows", "Editor.exe", "C:/Editor/Update.exe", "server:USA"},
		{"windows", "Editor.exe", "C:/Other/Update.exe", "direct"},
		{"windows", "C:/Editor/app-1.0/editor.exe", "C:/Editor/Update.exe", "server:USA"},
		{"windows", "C:/Tools/editor.exe", "C:/Tools/Update.exe", "direct"},
		{"windows", `C:\Editor\app-1.0\editor.exe`, "c:/editor/app-2.0/Editor.exe", "server:USA"},
		{"windows", `C:\Editor\app-1.0\editor.exe`, "C:/Elsewhere/editor.exe", "block"},
		{"windows", "Editor.exe", "", "block"},
		{"darwin", "/Applications/Example.app/", "/Applications/Example.app/Contents/Frameworks/Updater", "server:USA"},
		{"darwin", "/Applications/Example.app/", "/tmp/Example.app/Contents/MacOS/Example", "block"},
		{"darwin", "/Applications/Example.app/", "/Applications/Example.app.old/Contents/MacOS/Example", "block"},
		{"darwin", "/Applications/Example.app/", "/Applications/Example.app2/Contents/MacOS/Other", "direct"},
		{"darwin", "/Applications/Example.app/", "", "block"},
	} {
		t.Run(tc.os+"/"+tc.exe, func(t *testing.T) {
			apps := config.AppRoutes{"process": {Process: tc.match, Group: "manual", Server: "USA"}}
			rules, _ := apps.Apply(writeRules(t, "default: direct\n"), st)
			xc, _, err := Build(Plan{Config: cfg, State: st, Rules: rules, TUNName: "prtest0"})
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(xc)
			pb, err := core.LoadConfig("json", bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			matches, err := prepareProcessRules(pb)
			if err != nil {
				t.Fatal(err)
			}
			inst, err := core.New(pb)
			if err != nil {
				t.Fatal(err)
			}
			defer inst.Close()
			r := inst.GetFeature(routing.RouterType()).(routing.Router)
			for _, in := range []string{"tun", "socks"} {
				ctx := session.ContextWithInbound(context.Background(), &session.Inbound{Tag: in})
				dest := xnet.UDPDestination(xnet.ParseAddress("203.0.113.8"), 443)
				ctx = session.ContextWithOutbounds(ctx, []*session.Outbound{{Target: dest}})
				attrs := processAttributes(matches, tc.os, 123, tc.exe)
				route, err := r.PickRoute(&processContext{Context: routingsession.AsRoutingContext(ctx), attrs: attrs})
				if err != nil {
					t.Fatal(err)
				}
				want := tc.want
				if in == "socks" {
					want = "direct"
				}
				if got := route.GetOutboundTag(); got != want {
					t.Errorf("%s reached %q, want %q", in, got, want)
				}
			}
		})
	}
}

func TestUpdateNeverWidensDirect(t *testing.T) {
	for _, tc := range []struct{ os, match, exe string }{
		{"windows", `C:\app\app-1.0\tool.exe`, "C:/app/app-2.0/tool.exe"},
		{"windows", "Editor.exe", "C:/Editor/Update.exe"},
		{"windows", "Editor.exe", "C:/Editor/Editor.exe.old"},
		{"linux", "browser", "/usr/bin/browser (deleted)"},
		{"linux", "/opt/app/versions/abc/", "/opt/app/versions/def/bin/tool"},
		{"darwin", "/Applications/Example.app/", "/tmp/Example.app/Contents/MacOS/Example"},
	} {
		rules := []processRule{{key: "direct", patterns: []string{tc.match}}}
		if a := processAttributes(rules, tc.os, 123, tc.exe); a["direct"] != "" {
			t.Errorf("Direct exception %q followed %q", tc.match, tc.exe)
		}
	}
}

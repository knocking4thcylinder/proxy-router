//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"github.com/knocking4thcylinder/proxy-router/internal/update"
)

func TestPanelReleaseMetadata(t *testing.T) {
	for _, tc := range []struct{ channel, endpoint, body, want string }{
		{update.StableChannel, "latest", `{"tag_name":"v1.2.3"}`, "v1.2.3"},
		{update.NightlyChannel, "tags/nightly", `{"tag_name":"nightly","name":"v1.2.4-nightly.123"}`, "v1.2.4-nightly.123"},
		{update.StableChannel, "latest", `{"tag_name":"broken"}`, ""},
		{update.StableChannel, "latest", "", ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/repos/"+update.Repo+"/releases/"+tc.endpoint {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			if tc.body == "" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, tc.body)
		}))
		got := panelLatest(&update.Client{API: srv.URL}, tc.channel)
		srv.Close()
		if got != tc.want {
			t.Errorf("%s returned %q, want %q", tc.channel, got, tc.want)
		}
	}
}

func TestPanelReleaseStatus(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(panelTheme{})
	old := Version
	defer func() { Version = old }()
	Version = "v1.2.3"
	now := time.Now()
	for _, tc := range []struct {
		state         panelRelease
		label, action string
		due           bool
	}{
		{panelRelease{}, "App updates", "Check", true},
		{panelRelease{checking: true}, "Checking for updates…", "Check", false},
		{panelRelease{checked: now}, "Check failed", "Retry", false},
		{panelRelease{checked: now, latest: Version}, "Up to date", "Check", false},
		{panelRelease{checked: now, latest: "v1.2.4"}, "Update available", "Install", false},
		{panelRelease{checked: now.Add(-time.Hour), latest: "v1.2.2"}, "Up to date", "Check", true},
	} {
		p := &panel{release: tc.state}
		if tc.state.due() != tc.due {
			t.Errorf("%s due = %v", tc.label, !tc.due)
		}
		markup := test.RenderObjectToMarkup(p.updateRow(trayModel{}))
		if !strings.Contains(markup, tc.label) || !strings.Contains(markup, tc.action) {
			t.Errorf("want %q and %q in %s", tc.label, tc.action, markup)
		}
	}
	Version = "dev"
	if (panelRelease{}).due() {
		t.Error("automatic check on development build")
	}
}

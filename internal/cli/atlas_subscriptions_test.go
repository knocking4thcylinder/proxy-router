//go:build windows || (cgo && (darwin || linux))

package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestAtlasSubscriptionLifecycle(t *testing.T) {
	dir := t.TempDir()
	e, err := loadFromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	const token = "private-access-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+token || r.Header.Get("Authorization") != token {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Profile-Title", "Alpine")
		w.Header().Set("Subscription-Userinfo", "upload=256; download=256; total=1024; expire=1900000000")
		fmt.Fprint(w, "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls#Paris")
	}))
	defer srv.Close()
	run := func(action, name, value string) error {
		t.Helper()
		_, err := (atlasRequest{Action: action, Name: name, Value: value}).applyAtlas(dir, &pickerPrefs{}, nil)
		return err
	}
	state := func() *config.State {
		t.Helper()
		s, err := config.LoadState(dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, input := range []string{"https://%zz/" + token, srv.URL + "/" + token, "file:///" + token, ""} {
		if err := run("subAdd", "", input); err == nil || strings.Contains(err.Error(), token) {
			t.Fatalf("bad link error: %v", err)
		}
	}
	if len(state().Subscriptions) != 0 {
		t.Fatal("invalid links were saved")
	}
	// Exercise the shared fetch and first selection with an explicitly opted-in
	// local test server. Atlas itself never enables HTTP for new URLs.
	sub := &config.Subscription{URL: srv.URL + "/" + token, AllowHTTP: true, Headers: map[string]string{"Authorization": token}}
	if selected, err := e.addSubscription(t.Context(), sub, ""); err != nil || !selected || sub.Name != "Alpine" {
		t.Fatalf("add selected=%t name=%q err=%v", selected, sub.Name, err)
	}
	if err := run("subAdd", "alpine", "https://example.invalid/"+token); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("duplicate name: %v", err)
	}
	st := state()
	st.Manual = []*share.Server{{Name: "Oslo"}}
	st.Subscriptions = append(st.Subscriptions, &config.Subscription{Name: "Offline", URL: srv.URL + "/down", AllowHTTP: true, LastError: "legacy " + token, Servers: []*share.Server{{Name: "Cached"}}})
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	snapshot := func() atlasState {
		t.Helper()
		a, err := populateAtlas(atlasState{Default: "proxy"}, dir, pickerPrefs{}, config.AppRoutes{"GitHub": {Group: "Alpine", Server: "Paris"}})
		if err != nil || a.Problem != "" {
			t.Fatal(err, a.Problem)
		}
		data, err := json.Marshal(a)
		if err != nil || strings.Contains(string(data), token) || strings.Contains(string(data), srv.URL) || strings.Contains(string(data), "11111111-2222") {
			t.Fatal("exposed private state", err)
		}
		return a
	}
	a := snapshot()
	if len(a.Subscriptions) != 2 || !a.Subscriptions[1].Failed {
		t.Fatal(a.Subscriptions)
	}
	item := a.Subscriptions[0]
	if item.Servers != 1 || item.Fraction != 0.5 || item.Expires == "" || item.Usage == "" || !strings.Contains(item.Warning, "default") || !strings.Contains(item.Warning, "1 app rule") {
		t.Fatal(item)
	}
	if err := run("subUpdate", "Alpine", ""); err != nil {
		t.Fatal(err)
	}
	if state().Subscriptions[1].LastError != "legacy "+token {
		t.Fatal("updated the wrong subscription")
	}
	if err := run("subUpdateAll", "", ""); err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("partial refresh: %v", err)
	}
	st = state()
	if st.Subscriptions[1].Servers[0].Name != "Cached" || st.Subscriptions[1].LastError == "" || st.Selected.Name != "Paris" {
		t.Fatal("failed refresh lost cached servers or selection")
	}
	if err := run("subRemove", "Alpine", ""); err != nil {
		t.Fatal(err)
	}
	if s := state(); s.Selected != nil || len(s.Manual) != 1 || len(s.Subscriptions) != 1 || !snapshot().Rules[0].Blocked {
		t.Fatal("removal affected unrelated entries or lost the rule")
	}
	for _, action := range []string{"subUpdate", "subRemove"} {
		if err := run(action, "Alpine", ""); err == nil {
			t.Fatalf("%s stale name succeeded", action)
		}
	}
	if err := run("subRemove", "Offline", ""); err != nil || snapshot().Subscriptions == nil {
		t.Fatal("expected an empty array", err)
	}
}

func TestRefreshPreservesInterveningEdits(t *testing.T) {
	dir := t.TempDir()
	e, err := loadFromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := e.state
	st.Subscriptions = []*config.Subscription{{Name: "Old", URL: "https://example.org/a"}, {Name: "Keep", URL: "https://example.org/b"}}
	st.Manual = []*share.Server{{Name: "Oslo"}}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	other, err := config.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	other.Subscriptions = other.Subscriptions[1:]
	other.Select(other.Entries()[0])
	if err = other.Save(); err != nil {
		t.Fatal(err)
	}
	st.Subscriptions[1].UpdatedAt = time.Now()
	if err = e.saveUpdated(st.Subscriptions); err != nil {
		t.Fatal(err)
	}
	s, err := config.LoadState(dir)
	if err != nil || len(s.Subscriptions) != 1 || s.Subscriptions[0].UpdatedAt.IsZero() || s.Selected == nil || s.Selected.Name != "Oslo" {
		t.Fatal("overwrote a concurrent edit", err)
	}
}

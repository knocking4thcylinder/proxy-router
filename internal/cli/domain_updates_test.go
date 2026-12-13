package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

func testSnapshot(t *testing.T, extra string, skip string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tw := tar.NewWriter(gz)
	for file, name := range config.CatalogSources() {
		if name == skip {
			continue
		}
		body := config.AppDomains(name)[0] + "\n"
		switch name {
		case "YouTube":
			body = strings.Join(config.AppDomains(name), "\n") + "\n" + extra
		case "Gemini":
			body += "full:geminiweb-pa.clients.google.com\nfull:antigravity-pa.googleapis.com\nnotebooklm.google.com\n"
		}
		if err := tw.WriteHeader(&tar.Header{Name: "domain-list-community-master/data/" + file, Size: int64(len(body)), Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDomainRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service-domains.json")
	if got := loadCatalog(path).Domains("YouTube"); !slices.Equal(got, config.AppDomains("YouTube")) {
		t.Fatal("missing bundled fallback")
	}
	body := testSnapshot(t, `# new hosts
video.example.org @cn
full:static.example.org
domain:video.example.org
google.com
googleapis.com
ggpht.com
accounts.google.com
co.uk
gemini.google.com
include:google
regexp:.*
keyword:youtube
metrics.example.org @ads
`, "")
	requests, status := 0, 200
	client := &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.String() != domainURL || r.Method != "GET" {
			return nil, fmt.Errorf("unexpected request %v", r.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	update := func() error { return refreshCatalog(context.Background(), path, client) }
	if err := update(); err != nil {
		t.Fatal(err)
	}
	if err := update(); err != nil || requests != 1 {
		t.Fatal("fresh cache fetched again", err, requests)
	}
	c := loadCatalog(path)
	if len(c) != len(config.CatalogSources()) || len(c["YouTube"]) != len(config.AppDomains("YouTube"))+2 || !slices.Contains(c["YouTube"], "video.example.org") || !slices.Contains(c["YouTube"], "full:static.example.org") {
		t.Fatal("wrong YouTube list", c["YouTube"])
	}
	if len(c["Gemini"]) != len(config.AppDomains("Gemini"))+1 || !slices.Contains(c["Gemini"], "full:geminiweb-pa.clients.google.com") {
		t.Fatal("Gemini includes other products", c["Gemini"])
	}
	if !slices.Equal(c.Domains("Gmail"), config.AppDomains("Gmail")) {
		t.Fatal("lost bundled-only preset")
	}
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(path, stale, stale); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{body[:len(body)-4], []byte("bad"), testSnapshot(t, "", "Discord"), testSnapshot(t, "*.invalid.com", ""), make([]byte, 4<<20+1)} {
		body = bad
		if err := update(); err == nil {
			t.Fatal("accepted invalid update")
		}
	}
	body = testSnapshot(t, "new.example.org", "")
	status = 503
	if err := update(); err == nil {
		t.Fatal("accepted HTTP error")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(old, got) {
		t.Fatal("lost good snapshot", err)
	}
	status = 200
	if err := update(); err != nil {
		t.Fatal(err)
	}
	got := loadCatalog(path).Domains("YouTube")
	if !slices.Contains(got, "new.example.org") || slices.Contains(got, "video.example.org") {
		t.Fatal("stale entries after refresh")
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	if loadCatalog(path) != nil {
		t.Fatal("bad cache")
	}
	if err := update(); err != nil || loadCatalog(path) == nil {
		t.Fatal("did not repair cache", err)
	}
}

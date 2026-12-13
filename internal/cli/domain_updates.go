package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

// A single public snapshot for all presets. No configured apps, subscription
// data or destinations are sent to the source.
const domainURL = "https://codeload.github.com/v2fly/domain-list-community/tar.gz/refs/heads/master"

func domainCachePath() string {
	return filepath.Join(systemStateDir(), "service-domains.json")
}

func loadCatalog(path string) config.AppCatalog {
	data, err := os.ReadFile(path)
	var files map[string]string
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &files) != nil {
		return nil
	}
	catalog, _ := config.ParseAppCatalog(files)
	return catalog
}

// Read only selected regular files into memory. Never unpack the repository
// on disk or follow archive links. Read to EOF to verify the gzip checksum.
func domainSnapshot(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 {
		return nil, fmt.Errorf("invalid or oversized domain download")
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	data, err := io.ReadAll(io.LimitReader(gz, (12<<20)+1))
	if err != nil || len(data) > 12<<20 {
		return nil, fmt.Errorf("corrupt or oversized domain archive")
	}
	tr := tar.NewReader(bytes.NewReader(data))
	sources := config.CatalogSources()
	files := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		id, ok := strings.CutPrefix(h.Name, "domain-list-community-master/data/")
		name := sources[id]
		if !ok || name == "" {
			continue
		}
		if _, duplicate := files[name]; duplicate || h.Typeflag != tar.TypeReg || h.Size > 128<<10 {
			return nil, fmt.Errorf("invalid %s domain file", name)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[name] = string(b)
	}
	if _, err := config.ParseAppCatalog(files); err != nil {
		return nil, err
	}
	cache, err := json.Marshal(files)
	if err != nil || len(cache) > 1<<20 {
		return nil, fmt.Errorf("invalid or oversized domain cache")
	}
	return cache, nil
}

func refreshCatalog(ctx context.Context, path string, client *http.Client) error {
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) < 24*time.Hour && loadCatalog(path) != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, domainURL, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	cache, err := domainSnapshot(res.Body)
	if err != nil {
		return err
	}
	// Only public source files go in this system-wide cache.
	return config.WriteFileAtomic(path, cache, 0644)
}

func domainUpdateLoop(ctx context.Context, dir string) {
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if cfg, err := config.Load(dir); err == nil && cfg.AutoUpdateDomains && domainCacheDirOK() {
			if err := refreshCatalog(ctx, domainCachePath(), client); err != nil && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "domain update: keeping previous lists:", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

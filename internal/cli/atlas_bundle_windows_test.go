//go:build winui

package cli

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAtlasBundle(t *testing.T) {
	z, err := zip.NewReader(bytes.NewReader(atlasBundle), int64(len(atlasBundle)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if !fs.ValidPath(strings.TrimSuffix(f.Name, "/")) || strings.Contains(f.Name, `\`) {
			t.Fatalf("invalid bundle path %q", f.Name)
		}
	}
	t.Setenv("LocalAppData", t.TempDir())
	path, err := atlasPath("")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Atlas.exe", "Atlas.dll", "Atlas.runtimeconfig.json", "Assets/on.png", "Assets/Flags/de.png", "Assets/off-template.png"} {
		if info, err := os.Stat(filepath.Join(filepath.Dir(path), name)); err != nil || info.Size() == 0 {
			t.Fatalf("missing asset %s: %v", name, err)
		}
	}
	if second, err := atlasPath(""); err != nil || second != path {
		t.Fatalf("cached path: %q, %v", second, err)
	}
}

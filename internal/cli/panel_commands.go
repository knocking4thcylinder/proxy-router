//go:build cgo && (linux || darwin)

package cli

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// A login item often has a much shorter PATH than an interactive shell.
// Inspect executables without sourcing a shell profile or running commands.
func listCommands() []desktopApp {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	if home, err := os.UserHomeDir(); err == nil {
		// T3 installs managed CLIs outside PATH, one directory per version.
		dirs = append(dirs, managedCommandDirs(home)...)
		for _, sub := range []string{".local/bin", "bin", ".cargo/bin", "go/bin", ".bun/bin"} {
			dirs = append(dirs, filepath.Join(home, sub))
		}
	}
	return commandsIn(append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"))
}

func managedCommandDirs(home string) []string {
	root := filepath.Join(home, ".t3", "tools")
	tools, _ := os.ReadDir(root)
	var dirs []string
	for _, tool := range tools {
		if !tool.IsDir() {
			continue
		}
		dir := filepath.Join(root, tool.Name(), runtime.GOOS+"-"+runtime.GOARCH, "versions")
		versions, _ := os.ReadDir(dir)
		for _, version := range versions {
			if version.IsDir() {
				dirs = append(dirs, filepath.Join(dir, version.Name()))
			}
		}
	}
	return dirs
}

func commandsIn(dirs []string) []desktopApp {
	var apps []desktopApp
	seen := map[string]bool{}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir, err := filepath.EvalSymlinks(dir)
		if err != nil || seen[dir] {
			continue
		}
		seen[dir] = true
		files, _ := os.ReadDir(dir)
		for _, entry := range files {
			name := entry.Name()
			if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".old") || strings.ContainsAny(name, "\n\r") {
				continue
			}
			path := filepath.Join(dir, name)
			if entry.Type()&os.ModeSymlink != 0 {
				path, err = filepath.EvalSymlinks(path)
				if err != nil {
					continue
				}
			}
			matcher := commandMatcher(path)
			if seen[matcher] || !nativeCommand(path) {
				continue
			}
			seen[matcher] = true
			apps = append(apps, desktopApp{Name: commandLabel(matcher), Process: matcher})
		}
	}
	return apps
}

// Script paths never own sockets. Do not silently route their shared
// interpreter, which would affect unrelated scripts.
func nativeCommand(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return false
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	switch string(magic[:]) {
	case "\x7fELF", "\xcf\xfa\xed\xfe", "\xfe\xed\xfa\xcf", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf":
		return true
	}
	return false
}

// T3 replaces the version component on upgrade. Xray treats a trailing
// slash as a directory prefix, including versions installed after startup.
func antigravityVersions(path string) bool {
	return filepath.IsAbs(path) && strings.HasSuffix(path, "/.t3/tools/antigravity-acp/"+runtime.GOOS+"-"+runtime.GOARCH+"/versions/")
}

func commandMatcher(path string) string {
	if filepath.Base(path) == "antigravity" {
		root := filepath.Dir(filepath.Dir(path)) + "/"
		if antigravityVersions(root) {
			return root
		}
	}
	return path
}

func isCommandMatcher(path string) bool {
	return filepath.IsAbs(path) && (!strings.HasSuffix(path, "/") || antigravityVersions(path))
}

func commandLabel(path string) string {
	if antigravityVersions(path) {
		return "Antigravity CLI · T3"
	}
	name := filepath.Base(path)
	if name == "antigravity" && strings.Contains(path, "/.t3/tools/antigravity-acp/") {
		version := filepath.Base(filepath.Dir(path))
		return "Antigravity CLI · T3 " + version[:min(7, len(version))]
	}
	if name == "agy" {
		return "Antigravity CLI (agy)"
	}
	return name
}

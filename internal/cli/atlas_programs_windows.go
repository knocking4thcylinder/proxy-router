package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func commandMatcher(path string) string { return path }
func commandLabel(path string) string   { return filepath.Base(path) }
func isCommandMatcher(path string) bool { return filepath.IsAbs(path) }

// Desktop apps match an executable name. Commands keep the exact PATH
// entry. Never start a program while discovering possible matches.
func windowsPrograms(commands bool) []desktopApp {
	items := []desktopApp{}
	seen := map[string]bool{}
	add := func(name string) {
		if !strings.EqualFold(filepath.Ext(name), ".exe") || seen[strings.ToLower(name)] {
			return
		}
		seen[strings.ToLower(name)] = true
		items = append(items, desktopApp{strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), name})
	}
	if commands {
		dirs := filepath.SplitList(os.Getenv("PATH"))
		if home, err := os.UserHomeDir(); err == nil {
			dirs = append(dirs, managedCommandDirs(home)...)
			for _, p := range []string{"bin", ".local/bin", ".cargo/bin", "go/bin", ".bun/bin", "scoop/shims"} {
				dirs = append(dirs, filepath.Join(home, p))
			}
		}
		for _, dir := range dirs {
			if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
				continue
			}
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				if !entry.IsDir() {
					add(filepath.Join(dir, entry.Name()))
				}
			}
		}
	} else {
		for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
				key, err := registry.OpenKey(hive, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths`, registry.ENUMERATE_SUB_KEYS|view)
				if err != nil {
					continue
				}
				names, _ := key.ReadSubKeyNames(-1)
				key.Close()
				for _, name := range names {
					add(name)
				}
			}
		}
	}
	slices.SortFunc(items, func(a, b desktopApp) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return items
}

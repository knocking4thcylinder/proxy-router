//go:build linux && cgo

package cli

import (
	"bufio"
	"bytes"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
)

// Index the launchers once per short-lived panel process. The first
// lookup runs off the UI thread, even with multiple executable rows.
var installedApps = sync.OnceValue(indexDesktopApps)

func desktopIcon(process string) fyne.Resource {
	return installedApps().icon(process)
}

func listDesktopApps() []desktopApp { return installedApps().list }

type desktopApps struct {
	list                       []desktopApp
	paths, ids, names, aliases map[string]string
	roots                      []string
}

// Read launchers as data only. Neither Exec nor Icon is a shell command.
func indexDesktopApps() desktopApps {
	home, _ := os.UserHomeDir()
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local/share")
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	roots := append([]string{dataHome, filepath.Join(home, ".local/share/flatpak/exports/share")}, filepath.SplitList(dirs)...)
	roots = append(roots, "/var/lib/flatpak/exports/share")
	apps := desktopApps{paths: map[string]string{}, ids: map[string]string{}, names: map[string]string{}, aliases: map[string]string{}, roots: roots}
	// Earlier XDG search paths have priority.
	record := func(index map[string]string, key, icon string) {
		if key != "" && index[key] == "" {
			index[key] = icon
		}
	}
	seen := make(map[string]bool)
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			continue
		}
		dir := filepath.Join(root, "applications")
		files, _ := os.ReadDir(dir)
		for _, file := range files {
			id, ok := strings.CutSuffix(file.Name(), ".desktop")
			if !ok || file.IsDir() {
				continue
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			command, icon, name, hidden := launcher(filepath.Join(dir, file.Name()))
			if !hidden && name != "" && appExecutable(command) {
				// Use the process name for launchers that wrap the actual
				// executable (e.g. /usr/bin/chromium starts /usr/lib/chromium/chromium).
				apps.list = append(apps.list, desktopApp{Name: name, Process: filepath.Base(command)})
			}
			if icon == "" {
				continue
			}
			if filepath.IsAbs(command) {
				record(apps.paths, command, icon)
			}
			if command != "" {
				record(apps.names, filepath.Base(command), icon)
			}
			record(apps.ids, strings.ToLower(id), icon)
			record(apps.aliases, strings.ToLower(strings.TrimPrefix(filepath.Ext(id), ".")), icon)
		}
	}
	return apps
}

func (apps desktopApps) icon(process string) fyne.Resource {
	exe := filepath.Base(process)
	key := strings.ToLower(exe)
	name := apps.paths[process]
	if name == "" {
		name = apps.ids[key]
	}
	if name == "" {
		name = apps.names[exe]
	}
	if name == "" {
		name = apps.aliases[key]
	}
	if filepath.IsAbs(name) {
		return readAppIcon(name)
	}
	if name == "" {
		name = exe
	}
	if strings.Contains(name, "/") || name == "." || name == ".." {
		return nil
	}
	home, _ := os.UserHomeDir()
	for i, root := range append([]string{home}, apps.roots...) {
		if !filepath.IsAbs(root) {
			continue
		}
		dir := filepath.Join(root, "icons")
		if i == 0 {
			dir = filepath.Join(root, ".icons")
		}
		for _, size := range []string{"64x64", "96x96", "128x128", "48x48", "256x256", "32x32", "scalable", "512x512"} {
			ext := ".png"
			if size == "scalable" {
				ext = ".svg"
			}
			if icon := readAppIcon(filepath.Join(dir, "hicolor", size, "apps", name+ext)); icon != nil {
				return icon
			}
		}
		for _, ext := range []string{".png", ".svg"} {
			if icon := readAppIcon(filepath.Join(root, "pixmaps", name+ext)); icon != nil {
				return icon
			}
		}
	}
	return nil
}

// Do not accidentally assign every app that shares a launcher or runtime.
func appExecutable(command string) bool {
	switch filepath.Base(command) {
	case "", ".", "/", "env", "sh", "bash", "zsh", "dash", "flatpak", "snap", "wine", "wine64", "gio", "gtk-launch", "java", "python", "python3", "node", "electron", "xdg-open", "systemd-run":
		return false
	}
	return !strings.ContainsAny(command, "\r\n%")
}

func launcher(path string) (command, icon, name string, hidden bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, 256<<10))
	active := false
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if strings.HasPrefix(line, "[") {
			if active {
				break
			}
			active = line == "[Desktop Entry]"
			continue
		}
		if !active {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "Name":
			name = value
		case "NoDisplay", "Hidden", "Terminal":
			hidden = hidden || value == "true"
		case "Type":
			hidden = hidden || value != "Application"
		case "Exec":
			if rest, ok := strings.CutPrefix(value, "\""); ok {
				command, _, _ = strings.Cut(rest, "\"")
			} else if fields := strings.Fields(value); len(fields) > 0 {
				command = fields[0]
			}
		case "Icon":
			icon = value
		}
	}
	return
}

func readAppIcon(path string) fyne.Resource {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".png" && ext != ".svg" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil
	}
	if ext == ".png" {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width > 2048 || cfg.Height > 2048 {
			return nil
		}
	}
	return fyne.NewStaticResource(path, data)
}

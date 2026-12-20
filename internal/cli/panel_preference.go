package cli

import (
	"path/filepath"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

// The panel and tray are independent processes. A disconnected choice is
// a UI preference, not permission to change the service or CLI defaults.
func panelMode(dir string) *bool {
	data, err := config.ReadUserFile(dir, "panel-mode")
	if err != nil {
		return nil
	}
	switch string(data) {
	case "tun", "proxy":
		tun := string(data) == "tun"
		return &tun
	}
	return nil
}

func savePanelMode(dir string, tun bool) error {
	mode := "proxy"
	if tun {
		mode = "tun"
	}
	return config.WriteFileAtomic(filepath.Join(dir, "panel-mode"), []byte(mode), 0600)
}

func panelExperimental(dir string) *bool {
	data, err := config.ReadUserFile(dir, "panel-experimental")
	if err != nil {
		return nil
	}
	switch string(data) {
	case "on", "off":
		on := string(data) == "on"
		return &on
	}
	return nil
}

func savePanelExperimental(dir string, on bool) error {
	value := "off"
	if on {
		value = "on"
	}
	return config.WriteFileAtomic(filepath.Join(dir, "panel-experimental"), []byte(value), 0600)
}

func panelChannel(dir string) (string, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return "", err
	}
	return updateChannel(cfg.AutoUpdate.Channel), nil
}

func setAtlasDefault(dir, value string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	return config.SetDefaultRoute(cfg.RulesPath(), value)
}

// An explicit --channel authorizes a downgrade. Keep the normal
// updater's version guard unless the user chose a different channel.
func panelUpdateChannel(dir string) (string, error) {
	channel, err := panelChannel(dir)
	if channel == buildChannel() {
		return "", err
	}
	return channel, err
}

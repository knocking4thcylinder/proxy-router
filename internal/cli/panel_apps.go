//go:build cgo && (linux || darwin)

package cli

import (
	"fmt"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

var quickServices = []string{"Gemini", "YouTube", "ChatGPT", "Claude", "Discord", "Telegram"}

func appStatus(tun bool, st runStatus, routes config.AppRoutes) string {
	switch {
	case st.Mode == "proxy" || st.Mode == "" && !tun:
		return "Switch to All traffic"
	case st.Mode != "tun" || st.State != "running":
		return "Routes paused"
	case st.AppRevision == "":
		return "Restart the service"
	case st.AppRevision != routes.Revision():
		return "Waiting for reload"
	case st.BlockedApps > 0:
		return fmt.Sprintf("%d blocked", st.BlockedApps)
	default:
		return "Routes loaded"
	}
}

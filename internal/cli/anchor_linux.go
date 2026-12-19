//go:build linux

package cli

import (
	"sync/atomic"
	"time"
)

// lastTrayClick is the global click point, in physical pixels, of the last
// KDE StatusNotifierItem activation. The tray's click handler and the DBus
// monitor that records it run on different connections, so the handler may
// ask for it before the monitor has delivered the message.
var lastTrayClick atomic.Pointer[panelAnchor]
var usedTrayClick atomic.Pointer[panelAnchor]

// trayClickWait is how long a panel request waits for the monitor to catch
// up with the click that triggered it. A menu action may have no click
// coordinates of its own, so keep the previous point as a fallback.
const trayClickWait = 75 * time.Millisecond

// statusItemAnchor returns the last tray click point. Linux status items
// have no window frame to read, so watchTrayClicks records KDE's Activate
// and ContextMenu coordinates instead.
func statusItemAnchor() (panelAnchor, bool) {
	deadline := time.Now().Add(trayClickWait)
	previous := usedTrayClick.Load()
	for {
		// The monitor allocates a new point even for two clicks at the
		// same position. Don't let an old point win the next race.
		a := lastTrayClick.Load()
		if a != nil && a != previous {
			usedTrayClick.Store(a)
			return *a, true
		}
		if !time.Now().Before(deadline) {
			if a != nil {
				return *a, true
			}
			return panelAnchor{}, false
		}
		time.Sleep(3 * time.Millisecond)
	}
}

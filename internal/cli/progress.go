package cli

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Keep redirected CLI output clean. The tray consumes one status per line.
func downloadProgress(tray bool) func(int64, int64, bool) {
	if !tray {
		fi, err := os.Stderr.Stat()
		if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
			return nil
		}
	}
	var prev int64
	var changed time.Time
	return func(n, total int64, final bool) {
		if changed.IsZero() || n != prev {
			prev, changed = n, time.Now()
		}
		idle := time.Since(changed).Truncate(time.Second)
		if tray {
			fmt.Println("Downloading " + transferStatus(n, total, idle, false))
			return
		}
		fmt.Fprintf(os.Stderr, "\r%-60s", transferStatus(n, total, idle, true))
		if final {
			fmt.Fprintln(os.Stderr)
		}
	}
}

func transferStatus(n, total int64, idle time.Duration, bar bool) string {
	const mib = 1 << 20
	s := fmt.Sprintf("%.1f MiB", float64(n)/mib)
	if total > 0 {
		pct := min(100, 100*n/total)
		s = fmt.Sprintf("%d%% · %.1f/%.1f MiB", pct, float64(n)/mib, float64(total)/mib)
		if bar {
			k := int(pct / 5)
			s = "[" + strings.Repeat("=", k) + strings.Repeat(" ", 20-k) + "] " + s
		}
	}
	if idle >= 3*time.Second {
		if !bar {
			return "· waiting " + idle.String()
		}
		s += " · waiting " + idle.String()
	}
	return s
}

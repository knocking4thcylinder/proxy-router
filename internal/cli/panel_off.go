//go:build !windows && !(cgo && (linux || darwin))

package cli

import "github.com/spf13/cobra"

// panelCmd is omitted in builds without cgo or a native panel backend.
func panelCmd() *cobra.Command { return nil }

// panelAvailable says whether this build has the control window.
func panelAvailable(string) bool { return false }

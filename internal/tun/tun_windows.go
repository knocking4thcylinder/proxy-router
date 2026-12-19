package tun

import (
	"errors"
	"fmt"
	"net"

	"golang.org/x/sys/windows"
)

func RequireRoot() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("All traffic requires administrator permission on Windows")
	}
	return nil
}
func FreeName() (string, error) {
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("prtun%d", i)
		if _, err := net.InterfaceByName(name); err != nil {
			return name, nil
		}
	}
	return "", errors.New("no available Wintun adapter name")
}
func SocketMark() int { return 0 }

// Xray applies adapter addresses, routes, DNS and dynamic WFP filters in
// WindowsTun.Start and releases them on Close. Never modify a second adapter.
func Up(o Options) error   { return Sync(o) }
func Sync(o Options) error { _, err := net.InterfaceByName(o.Name); return err }
func Down(Options, bool)   {}
func Cleanup() error       { return nil }

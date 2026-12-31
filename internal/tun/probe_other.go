//go:build !darwin

package tun

// PrepareProbe needs no extra routing for interface-bound sockets here.
func PrepareProbe() (func(), error) { return func() {}, nil }

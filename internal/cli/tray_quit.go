//go:build linux || (darwin && cgo)

package cli

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// The panel can exit on its own (Escape, focus loss or idle timeout).
// Only an explicit quit should end the separate process that owns the icon.
// A datagram targets the tray for this config directory, even if the panel
// was started independently or the tray has been replaced by an update.
func trayQuitAddr(dir string) *net.UnixAddr {
	return &net.UnixAddr{Net: "unixgram", Name: filepath.Join(dir, "tray.sock")}
}

// Only the tray lock holder may bind or replace this socket.
func listenTrayQuit(dir string, quit func()) (func(), error) {
	addr := trayQuitAddr(dir)
	if fi, err := os.Lstat(addr.Name); err == nil && fi.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(addr.Name); err != nil {
			return nil, err
		}
	}
	conn, err := net.ListenUnixgram(addr.Net, addr)
	if err != nil {
		return nil, err
	}
	own, err := os.Lstat(addr.Name)
	if err != nil {
		conn.Close()
		return nil, err
	}
	closeSocket := func() {
		conn.Close()
		// During a macOS handoff the new tray binds before the old one exits.
		if fi, err := os.Lstat(addr.Name); err == nil && os.SameFile(own, fi) {
			_ = os.Remove(addr.Name)
		}
	}
	if err := os.Chmod(addr.Name, 0600); err != nil {
		closeSocket()
		return nil, err
	}
	go func() {
		var buf [5]byte // one extra byte rejects longer datagrams starting with "quit"
		for {
			n, err := conn.Read(buf[:])
			if err != nil {
				return
			}
			if string(buf[:n]) == "quit" {
				quit()
				return
			}
		}
	}()
	return closeSocket, nil
}

func requestTrayQuit(dir string) error {
	addr := trayQuitAddr(dir)
	if fi, err := os.Lstat(addr.Name); err == nil && fi.Mode()&os.ModeSocket == 0 {
		return errors.New("tray.sock is not a socket. Quit from the tray menu instead")
	}
	conn, err := net.DialUnix(addr.Net, nil, addr)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil // already stopped, or Atlas was launched on its own
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err = conn.Write([]byte("quit"))
	return err
}

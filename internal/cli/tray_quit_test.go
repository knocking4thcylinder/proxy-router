//go:build linux || (darwin && cgo)

package cli

import (
	"net"
	"os"
	"testing"
	"time"
)

func testTrayQuit(t *testing.T, dir string) <-chan struct{} {
	t.Helper()
	quit := make(chan struct{})
	stop, err := listenTrayQuit(dir, func() { close(quit) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return quit
}

func expectTrayQuit(t *testing.T, quit <-chan struct{}) {
	t.Helper()
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("tray did not receive quit")
	}
}

func TestTrayQuit(t *testing.T) {
	dir := t.TempDir()
	if err := requestTrayQuit(dir); err != nil {
		t.Fatalf("standalone panel: %v", err)
	}
	quit := testTrayQuit(t, dir)
	addr := trayQuitAddr(dir)
	info, err := os.Stat(addr.Name)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected private socket: %v, %v", info, err)
	}
	conn, err := net.DialUnix(addr.Net, nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, message := range []string{"show", "quit and restart"} {
		if _, err := conn.Write([]byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-quit:
		t.Fatal("unrecognized message quit the tray")
	case <-time.After(50 * time.Millisecond):
	}
	if err := requestTrayQuit(dir); err != nil {
		t.Fatal(err)
	}
	expectTrayQuit(t, quit)
}

func TestTrayQuitHandoff(t *testing.T) {
	dir := t.TempDir()
	stop, err := listenTrayQuit(dir, func() { t.Error("quit sent to old tray") })
	if err != nil {
		t.Fatal(err)
	}
	replacement := testTrayQuit(t, dir)
	stop()
	if err := requestTrayQuit(dir); err != nil {
		t.Fatal(err)
	}
	expectTrayQuit(t, replacement)
}

func TestTrayQuitPreservesFile(t *testing.T) {
	dir := t.TempDir()
	path := trayQuitAddr(dir).Name
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if stop, err := listenTrayQuit(dir, func() {}); err == nil {
		stop()
		t.Fatal("replaced a regular file")
	}
	if err := requestTrayQuit(dir); err == nil {
		t.Fatal("reported success for a blocked quit socket")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("file changed: %q, %v", data, err)
	}
}

func TestTrayQuitCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("tray commands require a non-root user")
	}
	dir := t.TempDir()
	previous := flagDir
	flagDir = dir
	t.Cleanup(func() { flagDir = previous })
	quit := testTrayQuit(t, dir)
	cmd := trayCmd()
	cmd.SetArgs([]string{"--quit"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	expectTrayQuit(t, quit)
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("quit initialized config files: %v, %v", files, err)
	}
}

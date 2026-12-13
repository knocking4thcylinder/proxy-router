//go:build linux || (darwin && cgo)

package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The panel and menu are separate processes. Serialize their update requests
// with the tray's automatic check, even when the panel has been hidden.
func (t *tray) lockUpdate() (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(t.dir, "tray-update.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("another update is in progress")
		}
		return nil, err
	}
	return f, nil
}

func (t *tray) manualUpdate(syncServices bool) {
	if !t.beginAction("Checking for updates…") {
		return
	}
	go func() {
		defer t.endAction()
		lock, err := t.lockUpdate()
		if err != nil {
			t.actionFailed("Update", err.Error(), err)
			return
		}
		defer lock.Close()
		args := []string{"--dir", t.dir, "update", "--password-dialog"}
		if syncServices {
			args = append(args, "--sync-services")
		}
		cmd := exec.Command(t.exe, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		result, err := readUpdateStatus(cmd, func(status string) {
			t.mu.Lock()
			t.busy = status
			t.mu.Unlock()
			t.poke()
		})
		if err != nil {
			msg := lastLines(stderr.String(), 3)
			if authCanceled(err, stderr.String()) {
				msg = "Authentication was cancelled."
			}
			if msg == "" {
				msg = err.Error()
			}
			t.actionFailed("Update", msg, err)
			return
		}
		notify("Proxy Router", result)
	}()
}

func readUpdateStatus(cmd *exec.Cmd, report func(string)) (string, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err = cmd.Start(); err != nil {
		return "", err
	}
	scanner := bufio.NewScanner(out)
	var last string
	for scanner.Scan() {
		last = scanner.Text()
		switch {
		case strings.HasPrefix(last, "Downloading "), last == "Updating services…":
			report(last)
		case last == "verifying SHA-256":
			report("Verifying download…")
		}
	}
	if scanner.Err() != nil {
		out.Close()
	}
	if err = cmd.Wait(); err != nil {
		return "", err
	}
	return last, scanner.Err()
}

// Installation commits by atomic rename only after service updates succeed.
// Re-exec the tray at its original path, keeping its PID and login manager.
// The kernel closes the tray lock on exec. The new tray takes it at startup.
func (t *tray) watchExecutable(original os.FileInfo) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for range tick.C {
		current, err := os.Stat(t.exe)
		if err != nil || os.SameFile(original, current) || !current.Mode().IsRegular() {
			continue
		}
		lock, err := t.lockUpdate()
		if err != nil {
			continue
		}
		panelRequest(panelSocket(t.dir), "quit", nil)
		err = unix.Exec(t.exe, []string{t.exe, "--dir", t.dir, "tray", "--foreground"}, os.Environ())
		lock.Close()
		t.actionFailed("Restart tray", fmt.Sprintf("Could not relaunch tray: %v", err), err)
		return
	}
}

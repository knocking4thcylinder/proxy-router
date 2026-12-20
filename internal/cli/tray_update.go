//go:build linux || (darwin && cgo)

package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"fyne.io/systray"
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
		channel, err := panelUpdateChannel(t.dir)
		if err != nil {
			t.actionFailed("Update", err.Error(), err)
			return
		}
		args := []string{"--dir", t.dir, "update", "--password-dialog"}
		if channel != "" {
			args = append(args, "--channel", channel)
		}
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
// AppKit needs a new process for a new menu bar item. On Linux keep the
// existing PID and login manager by replacing the process image in place.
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
		if runtime.GOOS == "darwin" {
			err = t.startReplacement()
		} else {
			panelRequest(panelSocket(t.dir), "quit", nil)
			err = unix.Exec(t.exe, []string{t.exe, "--dir", t.dir, "tray", "--foreground"}, os.Environ())
		}
		lock.Close()
		if err == nil {
			systray.Quit()
			return
		}
		t.actionFailed("Restart tray", fmt.Sprintf("Could not relaunch tray: %v", err), err)
		return
	}
}

func (t *tray) startReplacement() error {
	cmd := exec.Command(t.exe, "--dir", t.dir, "tray", "--foreground", "--tray-handoff")
	return startTrayReplacement(cmd, trayLock)
}

// ExtraFiles shares the locked file description across both processes until
// the old tray exits. A failed launch leaves the original tray in control.
func startTrayReplacement(cmd *exec.Cmd, lock *os.File) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	cmd.ExtraFiles = []*os.File{lock, writer}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return err
	}
	var ready [1]byte
	if err = reader.SetReadDeadline(time.Now().Add(30 * time.Second)); err == nil {
		_, err = io.ReadFull(reader, ready[:])
	}
	if err != nil || ready[0] != 1 {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if err == nil {
			err = errors.New("invalid tray readiness signal")
		}
		return fmt.Errorf("replacement tray did not start: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func inheritTrayLock(dir string) (*os.File, error) {
	const lockFD, readyFD = 3, 4
	unix.CloseOnExec(lockFD)
	unix.CloseOnExec(readyFD)
	lock := os.NewFile(lockFD, "tray.lock")
	ready := os.NewFile(readyFD, "tray ready")
	defer func() {
		if trayLock != lock {
			lock.Close()
			ready.Close()
		}
	}()
	info, err := lock.Stat()
	if err != nil {
		return nil, err
	}
	want, err := os.Stat(filepath.Join(dir, "tray.lock"))
	if err != nil || !os.SameFile(info, want) {
		return nil, errors.New("wrong tray lock inherited")
	}
	if pipe, err := ready.Stat(); err != nil || pipe.Mode()&os.ModeNamedPipe == 0 {
		return nil, errors.New("missing tray readiness pipe")
	}
	if err := unix.Flock(lockFD, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, err
	}
	trayLock = lock
	return ready, nil
}

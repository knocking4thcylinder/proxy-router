//go:build linux && cgo

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"
)

func init() {
	prepareTrayDesktop = preparePanelProcess
	nativePanel = runGPUI
	trayMenuEvents = true
}

// Keep the tray socket command-only. The child alone gets the Atlas bridge,
// via inherited pipes, with one JSON object per line in each direction.
func runGPUI(p *panel, ln net.Listener) error {
	path, err := atlasPath(p.t.exe)
	if errors.Is(err, exec.ErrNotFound) {
		return p.runFyne(ln)
	}
	if err == nil {
		var args []string
		if p.anchor != nil {
			args = append(args, p.anchor.String())
		}
		child := exec.Command(path, args...)
		child.Stderr = os.Stderr
		initial := p.atlasJSON([]byte(`{"Action":"state"}`))
		input, scanner, acknowledges, startErr := startGPUI(child, initial)
		if errors.Is(startErr, errNeedsX11) && os.Getenv("DISPLAY") != "" {
			child = exec.Command(path, args...)
			child.Stderr = os.Stderr
			child.Env = append(os.Environ(), "WAYLAND_DISPLAY=", "XDG_SESSION_TYPE=x11")
			input, scanner, acknowledges, startErr = startGPUI(child, initial)
		}
		if startErr == nil {
			return p.runGPUIChild(ln, child, input, scanner, initial, acknowledges)
		}
		err = startErr
	}
	notify("Atlas could not start", fmt.Sprintf("%v. Opening the fallback panel.", err))
	fmt.Fprintf(os.Stderr, "Atlas unavailable, opening the legacy panel: %v\n", err)
	return p.runFyne(ln)
}

var errNeedsX11 = errors.New("Wayland compositor lacks layer shell support")

// Wait for a real window before handing the tray socket to Atlas. A missing
// runtime library or unsupported graphics driver can fail after Start.
func startGPUI(child *exec.Cmd, initial []byte) (io.WriteCloser, *bufio.Scanner, bool, error) {
	input, err := child.StdinPipe()
	if err != nil {
		return nil, nil, false, err
	}
	output, err := child.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, nil, false, err
	}
	if err := child.Start(); err != nil {
		return nil, nil, false, err
	}
	timeout := time.AfterFunc(15*time.Second, func() { _ = child.Process.Kill() })
	scanner := bufio.NewScanner(output)
	var ready struct {
		Action       string
		Acknowledges bool
	}
	if err := json.NewEncoder(input).Encode(json.RawMessage(initial)); err == nil &&
		scanner.Scan() && json.Unmarshal(scanner.Bytes(), &ready) == nil && ready.Action == "ready" && timeout.Stop() {
		return input, scanner, ready.Acknowledges, nil
	}
	timeout.Stop()
	_ = child.Process.Kill()
	_ = child.Wait()
	if ready.Action == "x11" {
		return nil, nil, false, errNeedsX11
	}
	return nil, nil, false, errors.New("Atlas failed to open a window")
}

func (p *panel) runGPUIChild(ln net.Listener, child *exec.Cmd, input io.WriteCloser, scanner *bufio.Scanner, initial []byte, acknowledges bool) error {
	done := make(chan struct{})
	defer close(done)
	// A single encoder serializes writes, but tray commands bypass slow
	// scans and catalog requests. Only acknowledge a reveal once the UI
	// itself has handled it, including during panel shutdown.
	writer := &panelWriter{w: input}
	ack := make(chan uint64, 1)
	go func() {
		var serial uint64
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			b, _ := io.ReadAll(io.LimitReader(conn, 256))
			cmd, _, _ := parsePanelRequest(string(b))
			switch cmd {
			case "toggle", "show", "quit", "menu-open", "menu-close":
				serial++
				err = json.NewEncoder(writer).Encode(map[string]any{"Command": cmd, "Serial": serial})
				if err == nil && (cmd == "toggle" || cmd == "show") {
					if acknowledges {
						awaitPanelAck(conn, serial, ack, done)
					} else {
						// External Atlas builds predating the ready capability.
						_, _ = conn.Write([]byte("ok"))
					}
				}
			}
			conn.Close()
		}
	}()
	requests := make(chan []byte, 8)
	go func() {
		var loadApps sync.Once
		if acknowledges {
			var snapshot struct{ Rules []atlasRule }
			if json.Unmarshal(initial, &snapshot) == nil {
				var apps []desktopApp
				for _, rule := range snapshot.Rules {
					if rule.Kind == "Apps" {
						apps = append(apps, desktopApp{Process: rule.Value})
					}
				}
				if len(apps) != 0 {
					go writeDesktopIcons(writer, apps)
				}
			}
		}
		defer close(requests)
		for scanner.Scan() {
			var reply struct {
				Ack    uint64
				Action string
			}
			if json.Unmarshal(scanner.Bytes(), &reply) == nil && reply.Ack != 0 {
				select {
				case ack <- reply.Ack:
				case <-done:
					return
				}
				continue
			}
			if acknowledges && reply.Action == "apps" {
				loadApps.Do(func() { go func() { writeDesktopIcons(writer, listDesktopApps()) }() })
			}
			select {
			case requests <- bytes.Clone(scanner.Bytes()):
			case <-done:
				return
			}
		}
	}()
	err := p.serveGPUI(writer, requests, initial)
	_ = ln.Close()
	_ = input.Close()
	if err != nil {
		_ = child.Process.Kill()
	}
	if waitErr := child.Wait(); waitErr != nil {
		return fmt.Errorf("GPUI panel: %w", waitErr)
	}
	return err
}

// Read installed artwork off the request loop, in small batches to
// let menu commands through even with many installed launchers.
func writeDesktopIcons(w io.Writer, apps []desktopApp) {
	enc := json.NewEncoder(w)
	icons := map[string][]byte{}
	seen := map[string]bool{}
	remaining, batch := 4<<20, 0
	for _, app := range apps {
		if seen[app.Process] {
			continue
		}
		seen[app.Process] = true
		icon := desktopIcon(app.Process)
		if icon == nil || len(icon.Content()) > 128<<10 {
			continue
		}
		icons[app.Process] = icon.Content()
		remaining -= len(icon.Content())
		batch += len(icon.Content())
		if batch >= 128<<10 {
			if enc.Encode(map[string]any{"Command": "icons", "Icons": icons}) != nil || remaining <= 0 {
				return
			}
			icons = map[string][]byte{}
			batch = 0
		}
	}
	if len(icons) > 0 {
		_ = enc.Encode(map[string]any{"Command": "icons", "Icons": icons})
	}
}

type panelWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *panelWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(b)
}

func awaitPanelAck(c net.Conn, serial uint64, acks <-chan uint64, done <-chan struct{}) {
	timer := time.NewTimer(750 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-done:
			return
		case <-timer.C:
			return
		case n := <-acks:
			if n == serial {
				_, _ = c.Write([]byte("ok"))
				return
			}
		}
	}
}

func (p *panel) serveGPUI(w io.Writer, requests <-chan []byte, last []byte) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	enc := json.NewEncoder(w)
	for {
		snapshot := p.atlasJSON([]byte(`{"Action":"state"}`))
		if !bytes.Equal(snapshot, last) {
			if err := enc.Encode(json.RawMessage(snapshot)); err != nil {
				return err
			}
			last = snapshot
		}
		select {
		case <-tick.C:
		case request, ok := <-requests:
			if !ok {
				return nil
			}
			var q atlasRequest
			if err := json.Unmarshal(request, &q); err != nil {
				return err
			}
			switch q.Action {
			case "power", "mode", "select", "default", "favorite", "ping", "fastest",
				"catalog", "apps", "commands", "validate", "save", "delete", "section", "sectionTarget",
				"login", "auto", "folder", "config", "log", "rules", "restart", "check", "update":
				value, err := p.atlasAction(q)
				result := map[string]any{"Command": "done", "Action": q.Action, "Result": value}
				// The command can start an asynchronous tray operation.
				// Don't let a deferred dismissal race its first snapshot.
				p.t.mu.Lock()
				if p.t.busy != "" {
					result["Busy"] = true
					last = nil
				}
				p.t.mu.Unlock()
				if err != nil {
					result["Error"] = err.Error()
				}
				if err := enc.Encode(result); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unexpected GPUI action %q", q.Action)
			}
		}
	}
}

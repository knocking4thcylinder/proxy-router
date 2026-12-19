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
	"time"
)

func init() {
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
		input, scanner, startErr := startGPUI(child, initial)
		if startErr == nil {
			return p.runGPUIChild(ln, child, input, scanner, initial)
		}
		err = startErr
	}
	fmt.Fprintf(os.Stderr, "Atlas unavailable, opening the legacy panel: %v\n", err)
	return p.runFyne(ln)
}

// Wait for a real window before handing the tray socket to Atlas. A missing
// runtime library or unsupported graphics driver can fail after Start.
func startGPUI(child *exec.Cmd, initial []byte) (io.WriteCloser, *bufio.Scanner, error) {
	input, err := child.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	output, err := child.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	if err := child.Start(); err != nil {
		return nil, nil, err
	}
	timeout := time.AfterFunc(15*time.Second, func() { _ = child.Process.Kill() })
	scanner := bufio.NewScanner(output)
	var ready atlasRequest
	if err := json.NewEncoder(input).Encode(json.RawMessage(initial)); err == nil &&
		scanner.Scan() && json.Unmarshal(scanner.Bytes(), &ready) == nil && ready.Action == "ready" && timeout.Stop() {
		return input, scanner, nil
	}
	timeout.Stop()
	_ = child.Process.Kill()
	_ = child.Wait()
	return nil, nil, fmt.Errorf("Atlas failed to open a window")
}

func (p *panel) runGPUIChild(ln net.Listener, child *exec.Cmd, input io.WriteCloser, scanner *bufio.Scanner, initial []byte) error {
	done := make(chan struct{})
	defer close(done)
	commands := make(chan string)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			b, _ := io.ReadAll(io.LimitReader(conn, 256))
			_ = conn.Close()
			cmd, _, _ := parsePanelRequest(string(b))
			switch cmd {
			case "toggle", "show", "quit", "menu-open", "menu-close":
				select {
				case commands <- cmd:
				case <-done:
					return
				}
			}
		}
	}()
	requests := make(chan []byte)
	go func() {
		defer close(requests)
		for scanner.Scan() {
			select {
			case requests <- bytes.Clone(scanner.Bytes()):
			case <-done:
				return
			}
		}
	}()
	err := p.serveGPUI(input, commands, requests, initial)
	_ = input.Close()
	if err != nil {
		_ = child.Process.Kill()
	}
	if waitErr := child.Wait(); waitErr != nil {
		return fmt.Errorf("GPUI panel: %w", waitErr)
	}
	return err
}

func (p *panel) serveGPUI(w io.Writer, commands <-chan string, requests <-chan []byte, last []byte) error {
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
		case cmd := <-commands:
			if err := enc.Encode(map[string]string{"Command": cmd}); err != nil {
				return err
			}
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

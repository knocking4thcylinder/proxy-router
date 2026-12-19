//go:build linux && cgo && gpui

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func init() {
	nativePanel = runGPUI
	trayMenuEvents = true
}

// Keep the tray socket command-only. The child alone gets the Atlas bridge,
// via inherited pipes, with one JSON object per line in each direction.
func runGPUI(p *panel, ln net.Listener) error {
	var args []string
	if p.anchor != nil {
		args = append(args, p.anchor.String())
	}
	child := exec.Command(filepath.Join(filepath.Dir(p.t.exe), "proxy-router-atlas"), args...)
	child.Stderr = os.Stderr
	input, err := child.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := child.StdoutPipe()
	if err != nil {
		return err
	}
	defer output.Close()
	if err := child.Start(); err != nil {
		return err
	}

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
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			select {
			case requests <- bytes.Clone(scanner.Bytes()):
			case <-done:
				return
			}
		}
	}()
	err = p.serveGPUI(input, commands, requests)
	_ = input.Close()
	if err != nil {
		_ = child.Process.Kill()
	}
	if waitErr := child.Wait(); waitErr != nil {
		return fmt.Errorf("GPUI panel: %w", waitErr)
	}
	return err
}

func (p *panel) serveGPUI(w io.Writer, commands <-chan string, requests <-chan []byte) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	enc := json.NewEncoder(w)
	var last []byte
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

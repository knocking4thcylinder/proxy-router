//go:build darwin && cgo && atlas

package cli

/*
#cgo LDFLAGS: -L${SRCDIR}/atlas -lAtlas -L/usr/lib/swift -framework SwiftUI -framework AppKit
#include <stdlib.h>
void atlas_run(int x, int y, int anchored);
int atlas_command(const char *command, int x, int y, int anchored);
*/
import "C"

import (
	"io"
	"net"
	"runtime"
	"time"
	"unsafe"
)

var atlasPanel *panel

func init() {
	// AppKit must start on the initial OS thread.
	runtime.LockOSThread()
	nativePanel = runAtlas
}

//export atlas_request
func atlas_request(request *C.char) *C.char {
	// Swift serializes calls on a worker queue and frees the response.
	return C.CString(string(atlasPanel.atlasJSON([]byte(C.GoString(request)))))
}

func runAtlas(p *panel, ln net.Listener) error {
	atlasPanel = p
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			data, _ := io.ReadAll(io.LimitReader(c, 256))
			cmd, a, ok := parsePanelRequest(string(data))
			if cmd == "" {
				c.Close()
				continue
			}
			var anchored C.int
			if ok {
				anchored = 1
			}
			name := C.CString(cmd)
			if C.atlas_command(name, C.int(a.X), C.int(a.Y), anchored) != 0 {
				_, _ = c.Write([]byte("ok"))
			}
			c.Close()
			C.free(unsafe.Pointer(name))
		}
	}()
	if a := p.anchor; a != nil {
		C.atlas_run(C.int(a.X), C.int(a.Y), 1)
	} else {
		C.atlas_run(0, 0, 0)
	}
	return nil
}

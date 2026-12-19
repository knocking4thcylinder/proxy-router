//go:build cgo && linux && (!wayland || x11)

package cli

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>

// Ask the WM to update the mapped window without replacing its other states
// (in particular, _NET_WM_STATE_ABOVE). Keep normal focus for text entry.
static void skipTaskbar(Display *display, Window window) {
	XEvent event = {0};
	event.xclient.type = ClientMessage;
	event.xclient.window = window;
	event.xclient.message_type = XInternAtom(display, "_NET_WM_STATE", False);
	event.xclient.format = 32;
	event.xclient.data.l[0] = 1; // _NET_WM_STATE_ADD
	event.xclient.data.l[1] = XInternAtom(display, "_NET_WM_STATE_SKIP_TASKBAR", False);
	event.xclient.data.l[2] = XInternAtom(display, "_NET_WM_STATE_SKIP_PAGER", False);
	event.xclient.data.l[3] = 1; // application
	XSendEvent(display, DefaultRootWindow(display), False,
		SubstructureRedirectMask | SubstructureNotifyMask, &event);
	XFlush(display);
}
*/
import "C"

import (
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
	"github.com/go-gl/glfw/v3.4/glfw"
)

func skipPanelTaskbar(win fyne.Window) {
	native, ok := win.(driver.NativeWindow)
	if !ok || glfw.GetPlatform() != glfw.PlatformX11 {
		return
	}
	native.RunNative(func(ctx any) {
		if x, ok := ctx.(driver.X11WindowContext); ok && x.WindowHandle != 0 {
			C.skipTaskbar((*C.Display)(unsafe.Pointer(glfw.GetX11Display())), C.Window(x.WindowHandle))
		}
	})
}

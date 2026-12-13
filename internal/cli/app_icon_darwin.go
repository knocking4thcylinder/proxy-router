//go:build darwin && cgo

package cli

/*
#include <stdlib.h>
char *pr_installed_apps(void);
void *pr_app_icon(const char *process, int *length);
*/
import "C"

import (
	"encoding/json"
	"unsafe"

	"fyne.io/fyne/v2"
)

func desktopIcon(process string) fyne.Resource {
	name := C.CString(process)
	defer C.free(unsafe.Pointer(name))
	var size C.int
	data := C.pr_app_icon(name, &size)
	if data == nil {
		return nil
	}
	defer C.free(data)
	return fyne.NewStaticResource(process+".png", C.GoBytes(data, size))
}

func listDesktopApps() []desktopApp {
	data := C.pr_installed_apps()
	if data == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(data))
	var apps []desktopApp
	if err := json.Unmarshal([]byte(C.GoString(data)), &apps); err != nil {
		return nil
	}
	return apps
}

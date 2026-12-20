//go:build darwin && cgo

package cli

/*
#include <stdlib.h>
char *pr_installed_apps(void);
*/
import "C"

import (
	"encoding/json"
	"unsafe"
)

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

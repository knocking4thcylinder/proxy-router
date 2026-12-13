//go:build darwin && cgo

package cli

/*
#include <stdlib.h>
void *pr_app_icon(const char *process, int *length);
*/
import "C"

import (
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

//go:build !windows

package cli

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
)

// Check the opened descriptor, not the path. Don't block on a substituted
// FIFO or accept a file belonging to root or another user.
func openUpdateArchive(path string) (*os.File, error) {
	u, err := config.TargetUser()
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, errors.New("missing archive owner")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() || strconv.Itoa(int(st.Uid)) != u.Uid {
		f.Close()
		return nil, errors.New("expected a regular archive owned by the invoking user")
	}
	return f, nil
}

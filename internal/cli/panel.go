//go:build cgo && (linux || darwin)

package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

// panelCmd is the native Atlas control window the tray opens.
func panelCmd() *cobra.Command {
	var anchorFlag string
	cmd := &cobra.Command{
		Use:    "panel",
		Short:  "Show the control window",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Geteuid() == 0 {
				return errors.New("run the panel as your user, not root")
			}
			dir, err := configDir()
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			userT, sysT, err := targets()
			if err != nil {
				return err
			}
			anchor, hasAnchor := parsePanelAnchor(anchorFlag)
			p := &panel{t: &tray{dir: dir, exe: exe, userT: userT, sysT: sysT, kick: make(chan struct{}, 1)}}
			if hasAnchor {
				p.anchor = &anchor
			}
			preparePanelProcess()
			return p.run()
		},
	}
	cmd.Flags().StringVar(&anchorFlag, "anchor", "", "x,y of the tray icon's screen position")
	_ = cmd.Flags().MarkHidden("anchor")
	return cmd
}

type panel struct {
	t      *tray
	anchor *panelAnchor
	prefs  pickerPrefs
}

// Atlas builds register their native presentation loop. All frontends share
// the same single-instance lock, tray socket and service controller.
var nativePanel func(*panel, net.Listener) error

func (p *panel) run() error {
	// One panel serves every click: a second launch brings the running
	// window forward instead of opening another one. The lock lasts for
	// the panel's lifetime, and the lock file is never removed: deleting
	// it would let two later panels lock different inodes and both win.
	sock := panelSocket(p.t.dir)
	lock, err := lockPanel(sock)
	if err != nil {
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return fmt.Errorf("panel lock: %w", err)
		}
		// The owning panel may still be starting, so give it a moment to
		// bind the socket before deciding it is unreachable.
		if panelRequestWait(sock, "show", p.anchor, time.Second) {
			return nil
		}
		// The previous panel may have exited between connect and ACK.
		lock, err = lockPanel(sock)
		if err != nil {
			return errors.New("another panel is running but isn't answering")
		}
	}
	defer lock.Close()

	// We own the lock, so a socket at this path is left over from a panel
	// that exited without cleaning up.
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("panel socket: %w", err)
	}
	_ = os.Chmod(sock, 0o600)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(sock)
	}()

	p.prefs.load(p.t.dir)
	if nativePanel == nil {
		return errors.New("this build does not include the native Atlas panel")
	}
	return nativePanel(p, ln)
}

// lockPanel takes the panel's single-instance lock: the kernel drops it when
// the process exits, crashes included. The lock file is never removed, so a
// later panel can't race an earlier one by locking a fresh inode at the same
// path. EWOULDBLOCK means another panel holds it.
func lockPanel(sock string) (*os.File, error) {
	f, err := os.OpenFile(sock+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// panelRequestWait retries a request while the panel that owns the lock is
// still starting up and hasn't bound its socket yet.
func panelRequestWait(path, cmd string, a *panelAnchor, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if panelRequest(path, cmd, a) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// panelAvailable says whether this build has the native control panel.
func panelAvailable() bool { return nativePanel != nil }

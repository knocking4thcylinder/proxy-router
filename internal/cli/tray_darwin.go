//go:build cgo

package cli

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"fyne.io/systray"
	"golang.org/x/sys/unix"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/safetext"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
)

const trayUsesTemplate = true

// The updater creates a new file, then renames it over the executable.
// A PID older than that file survived an in-place exec by an older tray.
// Use birth time so touching a binary cannot trigger a restart.
func legacyTrayExec(exe os.FileInfo) bool {
	stat, ok := exe.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil {
		return false
	}
	started := proc.Proc.P_starttime.Nano()
	return started > 0 && stat.Birthtimespec.Nano() > started
}

// trayOpensPanelOnTap opens the panel on a left click, as menu bar apps do;
// the menu stays on the right click.
const trayOpensPanelOnTap = true

// iconLabelPad goes after the label of an item with an icon; macOS sizes
// menus right without it.
const iconLabelPad = ""

func panelAvailable(string) bool { return nativePanel != nil }

func trayMenuModifier() systray.KeyModifier { return systray.KeyModifierSuper }

func trayAvailable() error { return nil }

// menuLabel strips control and bidi characters from s, keeping its indent.
func menuLabel(s string) string {
	text := strings.TrimLeft(s, " ")
	return s[:len(s)-len(text)] + safetext.Clean(text, 100)
}

// elevated runs argv as root through AppleScript, which asks for the
// password in the standard macOS dialog. After a successful TUN action,
// the same authorization sets up passwordless connect and disconnect.
func elevated(argv []string) *exec.Cmd {
	return exec.Command("/usr/bin/osascript", "-e", fmt.Sprintf("do shell script %s with administrator privileges without altering line endings", appleString(elevatedShell(argv))))
}

func elevatedShell(argv []string) string {
	script := shellWords(argv)
	installed := service.BinaryPath(service.Target{Scope: service.System})
	toggle := sudoAction(argv) && (argv[5] == "start" || argv[0] == installed)
	restart := len(argv) >= 7 && argv[5] == "restart" && argv[6] == "--tun"
	if toggle || restart {
		// Initial installation (or migration) has to finish before the rule
		// can name a verified binary. Report setup errors in the tray log,
		// while keeping the exit status of the actual service action.
		allow := append(slices.Clone(argv[:5]), "tray", "--allow-sudo")
		script += " && { " + shellWords(allow) + " 2>&1 || :; }"
	}
	return script
}

func shellWords(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(words, " ")
}

func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// authCanceled reports whether the password dialog was dismissed.
func authCanceled(_ error, out string) bool { return strings.Contains(out, "(-128)") }

// openText opens a file in the default text editor, whatever its name
// says it is: plain "open" would run a .command file or launch an .app
// bundle the rules path pointed at. Anything that isn't a regular file is
// only revealed in Finder.
func openText(path string) {
	args := []string{"-R", path}
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		args = []string{"-t", path}
	}
	if err := exec.Command("open", args...).Start(); err != nil {
		notify("Couldn't open "+path, err.Error())
	}
}

func openFolder(dir string) {
	if err := exec.Command("open", dir).Start(); err != nil {
		notify("Couldn't open "+dir, err.Error())
	}
}

func copyText(s string) error {
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(s)
	return cmd.Run()
}

func notify(title, body string) {
	script := fmt.Sprintf("display notification %s with title %s", appleString(body), appleString(title))
	if err := exec.Command("osascript", "-e", script).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", title, body)
	}
}

const trayLabel = service.Label + ".tray"

func trayAutostartPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", trayLabel+".plist")
}

func trayAutostartEnabled() bool {
	_, err := os.Stat(trayAutostartPath())
	return err == nil
}

func trayAutostartEntry(exe, dir string) ([]byte, error) {
	esc := func(v string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(v))
		return b.String()
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>--dir</string>
		<string>%s</string>
		<string>tray</string>
		<string>--foreground</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`, esc(trayLabel), esc(exe), esc(dir))), nil
}

// setTrayAutostart writes or removes a LaunchAgent; launchd loads it at the
// next login (loading it now would start a second tray).
func setTrayAutostart(on bool, exe, dir string) error {
	path := trayAutostartPath()
	if !on {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	plist, err := trayAutostartEntry(exe, dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, plist, 0o644)
}

// syncTrayAutostart updates an existing login entry to run this build and
// config directory. Entries written by older builds, or before the binary
// or config moved, otherwise fail silently at login.
func syncTrayAutostart(exe, dir string) {
	path := trayAutostartPath()
	old, err := os.ReadFile(path)
	if err != nil {
		return
	}
	entry, err := trayAutostartEntry(exe, dir)
	if err != nil || string(old) == string(entry) {
		return
	}
	_ = setTrayAutostart(true, exe, dir)
}

// trayAttachedToTerminal reports whether --foreground was run from a
// terminal. A login item has no terminal and its outputs may be a pipe
// that closes, where writing would kill the process with SIGPIPE.
func trayAttachedToTerminal() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		if _, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA); err == nil {
			return true
		}
	}
	return false
}

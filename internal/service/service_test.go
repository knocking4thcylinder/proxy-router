package service

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStagingKeepsRunningBinaryAlive(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no background service on this platform")
	}
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Fatal(err)
	}
	// Multicall coreutils selects the command by the executable name.
	dst := filepath.Join(t.TempDir(), "cat")
	if err := copyBinary(cat, dst); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, dst)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	reader := bufio.NewReader(out)
	check := func(message string) {
		t.Helper()
		if _, err := io.WriteString(in, message+"\n"); err != nil {
			t.Fatal(err)
		}
		if got, err := reader.ReadString('\n'); err != nil || got != message+"\n" {
			t.Fatalf("running process returned %q, %v", got, err)
		}
	}
	check("before")
	if err := os.WriteFile(dst+".new", []byte("#!/bin/sh\necho updated\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := copyBinary(dst+".new", dst); err != nil {
		t.Fatal(err)
	}
	check("after")
	if got, err := exec.CommandContext(ctx, dst).Output(); err != nil || string(got) != "updated\n" {
		t.Fatalf("next start returned %q, %v", got, err)
	}
}

// TestDefinitionLints checks the generated plist / unit with the platform's
// own validator, including arguments that need quoting.
func TestDefinitionLints(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("no service support")
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []Scope{User, System} {
		s := Spec{
			Target: Target{Scope: scope, User: u},
			Binary: "/tmp/dir with space/proxy-router",
			Args:   []string{"--dir", "/home/a b/.config/proxy-router", "run", "--service", "--tun", `we"ird$%&<>`},
		}
		def := Definition(s)
		dir := t.TempDir()
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" {
			path := filepath.Join(dir, Label+".plist")
			if err := os.WriteFile(path, def, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := exec.LookPath("plutil"); err != nil {
				t.Skip("no plutil")
			}
			cmd = exec.Command("plutil", "-lint", path)
		} else {
			path := filepath.Join(dir, Unit)
			if err := os.WriteFile(path, def, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := exec.LookPath("systemd-analyze"); err != nil {
				t.Skip("no systemd-analyze")
			}
			// verify needs the binary to exist.
			bin := filepath.Join(dir, "bin dir", "proxy-router")
			_ = os.MkdirAll(filepath.Dir(bin), 0o755)
			_ = os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755)
			s.Binary = bin
			if err := os.WriteFile(path, Definition(s), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd = exec.Command("systemd-analyze", "verify", "--man=no", path)
			if scope == User {
				cmd.Args = append(cmd.Args[:2], append([]string{"--user"}, cmd.Args[2:]...)...)
			}
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s\n%s", scope, err, out, def)
		}
		if strings.TrimSpace(string(out)) != "" && runtime.GOOS == "linux" {
			t.Fatalf("%s: %s\n%s", scope, out, def)
		}
	}
}

func TestSpecCheck(t *testing.T) {
	ok := Spec{Binary: "/var/lib/proxy-router/proxy-router", Args: []string{"--dir", "/home/a b/.config/pr $%\"'\\", "run"}}
	if err := ok.Check(); err != nil {
		t.Fatalf("rejected %q: %v", ok.Args, err)
	}
	for _, bad := range []string{
		"/home/u\n[Service]\nExecStartPre=/bin/sh -c id",
		"/home/u\r",
		"/home/u\x00",
		"/home/u\t",
		"/home/u\x1b[2J",
		"/home/u\x7f",
		"/home/u\u0085",
		"/home/u\xff",
	} {
		s := Spec{Binary: ok.Binary, Args: []string{"--dir", bad, "run"}}
		if err := s.Check(); err == nil {
			t.Errorf("accepted arg %q", bad)
		}
		s = Spec{Binary: bad, Args: ok.Args}
		if err := s.Check(); err == nil {
			t.Errorf("accepted binary %q", bad)
		}
	}
}

// TestWriteAtomicReplacesSymlink: a symlink at the destination is
// replaced, not written through.
func TestWriteAtomicReplacesSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "unit")
	if err := os.Symlink(victim, dst); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(dst, strings.NewReader("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("wrote through the symlink: %q", b)
	}
	if fi, err := os.Lstat(dst); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("destination isn't a regular file: %v %v", fi, err)
	}
}

func TestUserFilesNotAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	u := &user.User{Uid: "12345", Gid: "12345", Username: "nobody-test", HomeDir: t.TempDir()}
	tg := Target{Scope: User, User: u}
	if _, err := InstallBinary(tg); err == nil {
		t.Error("InstallBinary wrote a user's files as root")
	}
	if err := writeDefinition(tg, DefinitionPath(tg), nil); err == nil {
		t.Error("writeDefinition wrote a user's files as root")
	}
	if err := Remove(tg); err == nil {
		t.Error("Remove deleted a user's files as root")
	}
}

func TestBinaryForInspectionScope(t *testing.T) {
	// No user is needed to reject this. On supported platforms, resolving
	// the binary path first would require dereferencing the user.
	if path, err := binaryForInspection(Target{Scope: User}, 0); err == nil || path != "" {
		t.Fatalf("root accepted a user service's binary: %q, %v", path, err)
	}
	target := Target{Scope: User, User: &user.User{HomeDir: t.TempDir()}}
	if path, err := binaryForInspection(target, 1000); err != nil || path != BinaryPath(target) {
		t.Fatalf("user inspection path = %q, %v; want %q", path, err, BinaryPath(target))
	}
}

func TestRootLookPath(t *testing.T) {
	// A program planted in $PATH is never picked.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, name := range []string{"sh", "systemctl", "launchctl", "no-such-program"} {
		p := rootLookPath(name)
		if !strings.HasPrefix(p, "/usr/") && !strings.HasPrefix(p, "/sbin/") && !strings.HasPrefix(p, "/bin/") {
			t.Errorf("%s: %s is outside %s", name, p, rootPath)
		}
	}
	if p := rootLookPath("sh"); !exists(p) {
		t.Errorf("sh: %s doesn't exist", p)
	}
}

// TestSystemHardening checks the root TUN service is confined and the
// user service isn't touched.
func TestSystemHardening(t *testing.T) {
	var want []string
	switch runtime.GOOS {
	case "linux":
		want = []string{
			"NoNewPrivileges=yes", "ProtectSystem=strict", "ProtectHome=read-only", "PrivateTmp=yes",
			"DevicePolicy=closed", "DeviceAllow=/dev/net/tun rw", "StandardOutput=journal",
			"StateDirectory=proxy-router", "RuntimeDirectory=proxy-router", "UMask=0077",
			"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE CAP_DAC_READ_SEARCH CAP_SYS_PTRACE",
			"SystemCallFilter=~@debug ptrace process_vm_readv process_vm_writev pidfd_getfd process_madvise kcmp",
			"SystemCallErrorNumber=EPERM",
			"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
			"Environment=PATH=/usr/sbin:/usr/bin:/sbin:/bin",
		}
	case "darwin":
		want = []string{"<key>Umask</key>", "<string>/var/log/proxy-router.log</string>"}
	default:
		t.Skip("no service support")
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	sys := string(Definition(Spec{Target: Target{Scope: System, User: u}, Binary: "/bin/true"}))
	usr := string(Definition(Spec{Target: Target{Scope: User, User: u}, Binary: "/bin/true"}))
	for _, w := range want {
		if !strings.Contains(sys, w) {
			t.Errorf("system definition lacks %q:\n%s", w, sys)
		}
		if strings.Contains(usr, w) {
			t.Errorf("user definition has %q:\n%s", w, usr)
		}
	}
	for _, bad := range []string{"PrivateNetwork", "PrivateDevices"} {
		if strings.Contains(sys, bad) {
			t.Errorf("system definition has %s, which would break TUN", bad)
		}
	}
}

func TestSameContents(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Larger than one comparison chunk, to exercise the loop.
	big := make([]byte, 3*(64<<10)+123)
	for i := range big {
		big[i] = byte(i * 7)
	}
	a := write("a", big)
	b := write("b", big)
	if same, err := sameContents(a, b); err != nil || !same {
		t.Fatalf("identical files: same=%v err=%v", same, err)
	}
	if same, err := sameContents(a, write("short", big[:len(big)-1])); err != nil || same {
		t.Fatalf("different sizes: same=%v err=%v", same, err)
	}
	diff := append([]byte(nil), big...)
	diff[len(diff)/2] ^= 0xff
	if same, err := sameContents(a, write("diff", diff)); err != nil || same {
		t.Fatalf("different contents: same=%v err=%v", same, err)
	}
	if _, err := sameContents(a, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing file: want an error")
	}
}

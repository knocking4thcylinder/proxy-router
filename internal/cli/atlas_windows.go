package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/windows"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
	"github.com/knocking4thcylinder/proxy-router/internal/update"
)

type panel struct {
	dir   string
	prefs pickerPrefs
}

func notify(title, body string)   { fmt.Fprintln(os.Stderr, title, body) }
func elevated([]string) *exec.Cmd { return nil }
func panelAvailable() bool        { return true }

func trayCmd() *cobra.Command {
	return &cobra.Command{Use: "tray", Short: "Start the Windows notification area icon", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return launchAtlas(true) }}
}
func launchAtlas(tray bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	ui, err := atlasPath(exe)
	if err != nil {
		return err
	}
	args := []string{"--cli", exe, "--dir", dir}
	if tray {
		args = append(args, "--tray")
	}
	cmd := exec.Command(ui, args...)
	cmd.Dir = filepath.Dir(ui)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start WinUI panel: %w", err)
	}
	// A framework-dependent executable may start and immediately fail
	// inside the runtime host. Surface that failure to the CLI caller.
	defer cmd.Process.Release()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err == nil {
		defer windows.CloseHandle(h)
		if result, err := windows.WaitForSingleObject(h, 1500); err == nil && result == windows.WAIT_OBJECT_0 {
			var code uint32
			if windows.GetExitCodeProcess(h, &code) == nil && code != 0 {
				return fmt.Errorf("Atlas exited at startup (0x%08x). Check that .NET 10 Desktop Runtime and Windows App Runtime 2.7 match this build", code)
			}
		}
	}
	return nil
}
func panelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "panel", Short: "Open the WinUI 3 routing panel", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return launchAtlas(false) }}
	cmd.AddCommand(&cobra.Command{Use: "bridge", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		dir, err := configDir()
		if err != nil {
			return err
		}
		p := &panel{dir: dir}
		p.prefs.load(dir)
		// Reserve stdout for replies, including while creating the initial config.
		out := os.Stdout
		os.Stdout = os.Stderr
		defer func() { os.Stdout = out }()
		return p.serve(os.Stdin, out)
	}})
	var tun, staged bool
	var parent uint32
	worker := &cobra.Command{Use: "worker <stop-event>", Hidden: true, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return runPanelWorker(cmd.Context(), args[0], parent, tun, staged)
	}}
	worker.Flags().Uint32Var(&parent, "parent", 0, "Atlas process ID")
	worker.Flags().BoolVar(&staged, "staged", false, "Wait for the tray to release the previous worker")
	worker.Flags().BoolVar(&tun, "tun", false, "Use the Windows tunnel")
	cmd.AddCommand(worker)
	return cmd
}

// Only the process created by Atlas listens to this per-session event.
// A separate CLI run never receives panel stop or restart commands.
func runPanelWorker(ctx context.Context, name string, parent uint32, tun, staged bool) (runErr error) {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath(dir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	defer func() {
		if runErr != nil {
			fmt.Fprintln(log, runErr)
		}
	}()
	os.Stdout, os.Stderr = log, log
	if !strings.HasPrefix(name, `Local\ProxyRouter.Stop.`) {
		return errors.New("invalid panel session")
	}
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	handle, err := windows.OpenEvent(windows.SYNCHRONIZE, false, ptr)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	owner, err := windows.OpenProcess(windows.SYNCHRONIZE, false, parent)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(owner)
	if _, err = loadFromDir(dir); err != nil {
		return err
	}
	// UAC and config validation must succeed before the current worker stops.
	if staged {
		open := func(suffix string, rights uint32) (windows.Handle, error) {
			key, err := windows.UTF16PtrFromString(name + suffix)
			if err != nil {
				return 0, err
			}
			return windows.OpenEvent(rights, false, key)
		}
		ready, err := open(".Ready", windows.EVENT_MODIFY_STATE)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(ready)
		start, err := open(".Start", windows.SYNCHRONIZE)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(start)
		if err = windows.SetEvent(ready); err != nil {
			return err
		}
		outcome, err := windows.WaitForMultipleObjects([]windows.Handle{handle, owner, start}, false, 60000)
		if err != nil {
			return err
		}
		if outcome != windows.WAIT_OBJECT_0+2 {
			return errors.New("routing switch cancelled before startup")
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			result, err := windows.WaitForMultipleObjects([]windows.Handle{handle, owner}, false, 250)
			if err != nil || result != uint32(windows.WAIT_TIMEOUT) {
				cancel()
				return
			}
		}
	}()
	if err := run(ctx, runOptions{tun: tun, noTUN: !tun}); err != nil {
		return err
	}
	return nil
}

func (p *panel) serve(in io.Reader, out io.Writer) error {
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		if _, err := fmt.Fprintln(out, string(p.atlasJSON(scan.Bytes()))); err != nil {
			return err
		}
	}
	return scan.Err()
}

func (p *panel) snapshot() (atlasState, error) {
	a := atlasState{Icon: "off", Status: "Disconnected", Rules: []atlasRule{}, Servers: []atlasServer{}, Addresses: map[string]string{}}
	e, err := loadFromDir(p.dir)
	if err != nil {
		a.Problem = err.Error()
		return a, nil
	}
	if cur, ok := e.state.Current(); ok {
		a.Current = serverID{cur.Group, cur.Server.Name}
		a.Auto = e.state.Selected.Auto
	}
	a.Tun = e.cfg.TUN.Enabled
	if mode := panelMode(p.dir); mode != nil {
		a.Tun = *mode
	}
	if e.cfg.AutoUpdate.Enabled && update.IsRelease(version()) {
		a.UpdateSeconds = int64(e.cfg.AutoUpdate.Interval.D() / time.Second)
	}
	if rules, err := config.LoadRules(e.cfg.RulesPath()); err != nil {
		a.Problem = err.Error()
	} else {
		a.Default = rules.Default
	}
	routes, err := config.LoadAppRoutes(p.dir)
	if err != nil {
		a.Problem = err.Error()
	} else {
		a.Revision = routes.Revision()
	}
	st, live := readRunStatus(p.dir)
	a.Note = "Disconnected"
	if live {
		a.Connected = true
		a.Tun = st.Mode == "tun"
		a.Status = "Connected"
		a.Icon = "on"
		if st.HTTP != "" {
			a.Addresses["HTTP"] = st.HTTP
		}
		if st.Socks != "" {
			a.Addresses["SOCKS5"] = st.Socks
		}
		switch {
		case st.ProxyError != "":
			a.Note = "Proxy unavailable · TUN on"
			a.Problem = st.ProxyError
			a.ProxyError = st.ProxyError
		case st.State == "waiting":
			a.Icon = "waiting"
			a.Status = "Waiting: " + st.Waiting
			a.Note = a.Status
		case !a.Tun:
			a.Note = "Proxy only · Rules paused"
		case st.AppRevision != a.Revision:
			a.Note = "Waiting for reload"
		case st.BlockedApps > 0:
			a.Note = fmt.Sprintf("%d blocked", st.BlockedApps)
		default:
			a.Note = fmt.Sprintf("%d rules live", len(routes))
			if len(routes) == 1 {
				a.Note = "1 rule live"
			}
		}
	}
	state, err := populateAtlas(a, p.dir, p.prefs, routes)
	if state.Revision == "" {
		state.Note = "Can’t read routing rules"
	}
	return state, err
}

func (p *panel) selectServer(group, name string) bool {
	state, err := config.LoadState(p.dir)
	if err != nil {
		return false
	}
	for _, entry := range state.Entries() {
		if entry.Group == group && entry.Server.Name == name {
			state.Select(entry)
			return state.Save() == nil
		}
	}
	return false
}

func (p *panel) atlasAction(q atlasRequest) (any, error) {
	switch q.Action {
	case "state":
		return p.snapshot()
	case "apps", "commands":
		return windowsPrograms(q.Action == "commands"), nil
	case "rules":
		e, err := loadFromDir(p.dir)
		if err != nil {
			return nil, err
		}
		return e.cfg.RulesPath(), nil
	case "checkTUN":
		return nil, preflightTUNStart(context.Background(), "", "")
	case "channel":
		return panelUpdateChannel(p.dir)
	case "ping":
		e, err := loadFromDir(p.dir)
		if err != nil {
			return nil, err
		}
		opts, _ := e.pingOptions(16)
		opts.DownloadURL = ""
		if len(e.state.Entries()) == 0 {
			return nil, errors.New("No servers to test")
		}
		results := engine.Ping(context.Background(), e.state.Entries(), opts)
		saveScanCache(p.dir, results, false, time.Now())
		if _, ok := pickFastest(results); !ok {
			return nil, errors.New("No server responded")
		}
		return nil, nil
	case "fastest", "update":
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		args := []string{"--dir", p.dir}
		if q.Action == "fastest" {
			args = append(args, "use", "--fastest")
		} else {
			channel, err := panelUpdateChannel(p.dir)
			if err != nil {
				return nil, err
			}
			args = append(args, "update")
			if channel != "" {
				args = append(args, "--channel", channel)
			}
		}
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return nil, fmt.Errorf("%s failed: %s", q.Action, msg)
			}
			return nil, fmt.Errorf("%s failed: %w", q.Action, err)
		}
		if q.Action == "fastest" {
			return nil, p.fastestSelected(p.dir)
		}
		return nil, nil
	}
	return q.applyAtlas(p.dir, &p.prefs, p.selectServer)
}

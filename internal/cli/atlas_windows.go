package cli

import (
	"bufio"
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
	return cmd.Process.Release()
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
	var tun bool
	var parent uint32
	worker := &cobra.Command{Use: "worker <stop-event>", Hidden: true, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return runPanelWorker(cmd.Context(), args[0], parent, tun)
	}}
	worker.Flags().Uint32Var(&parent, "parent", 0, "Atlas process ID")
	worker.Flags().BoolVar(&tun, "tun", false, "Use the Windows tunnel")
	cmd.AddCommand(worker)
	return cmd
}

// Only the process created by Atlas listens to this per-session event.
// A separate CLI run never receives panel stop or restart commands.
func runPanelWorker(ctx context.Context, name string, parent uint32, tun bool) error {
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
	dir, err := configDir()
	if err != nil {
		return err
	}
	if _, err = loadFromDir(dir); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath(dir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	os.Stdout, os.Stderr = log, log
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
		fmt.Fprintln(log, err)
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
	a := atlasState{Icon: "off", Default: "proxy", Status: "Disconnected", Rules: []atlasRule{}, Servers: []atlasServer{}, Addresses: map[string]string{}}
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
		}
	}
	state, err := populateAtlas(a, p.dir, p.prefs, routes)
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
	case "ping":
		e, err := loadFromDir(p.dir)
		if err != nil {
			return nil, err
		}
		opts, _ := e.pingOptions(16)
		opts.DownloadURL = ""
		results := engine.Ping(context.Background(), e.state.Entries(), opts)
		saveScanCache(p.dir, results, false, time.Now())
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
			args = append(args, "update")
		}
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("%s failed: %w", q.Action, err)
		}
		if q.Action == "fastest" {
			return nil, setAtlasDefault(p.dir, "proxy")
		}
		return nil, nil
	}
	return q.applyAtlas(p.dir, &p.prefs, p.selectServer)
}

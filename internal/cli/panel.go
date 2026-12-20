//go:build cgo && (linux || darwin)

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
)

// panelCmd is the control window the tray opens: the status and the
// server on one screen, the server picker and settings on separate pages.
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

// The Iris palette.
var (
	pBg      = hexColor("#131323")
	pCard    = hexColor("#1e1e31")
	pLine    = color.NRGBA{255, 255, 255, 18}
	pText    = hexColor("#f6f5ff")
	pMute    = hexColor("#acacc8")
	pDim     = hexColor("#9797b3")
	pAcc     = hexColor("#756af2")
	pAccInk  = hexColor("#b6afff")
	pAccSoft = color.NRGBA{120, 107, 242, 40}
	pInset   = hexColor("#0e0e1a")
	pSeg     = hexColor("#333151")
	pGood    = hexColor("#8edec9")
	pWarn    = hexColor("#facc15")
	pBad     = hexColor("#f87171")
	pNone    = color.NRGBA{}
)

func hexColor(s string) color.NRGBA {
	var r, g, b uint8
	fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b)
	return color.NRGBA{r, g, b, 255}
}

// panelTheme is Fyne's dark theme in the Iris colors, with no padding:
// the panel spaces things itself.
type panelTheme struct{}

func (panelTheme) Color(n fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	switch n {
	case theme.ColorNameBackground, theme.ColorNameOverlayBackground, theme.ColorNameMenuBackground:
		return pBg
	case theme.ColorNameDisabled:
		return pMute
	case theme.ColorNameInputBorder:
		return pLine
	case theme.ColorNameInputBackground:
		return pInset
	case theme.ColorNameForeground:
		return pText
	case theme.ColorNamePrimary:
		return pAcc
	case theme.ColorNameHyperlink:
		return pAccInk
	case theme.ColorNameSuccess:
		return pGood
	case theme.ColorNameWarning:
		return pWarn
	case theme.ColorNameError:
		return pBad
	case theme.ColorNameScrollBar:
		return color.NRGBA{255, 255, 255, 40}
	}
	return theme.DefaultTheme().Color(n, theme.VariantDark)
}
func (panelTheme) Font(s fyne.TextStyle) fyne.Resource     { return theme.DefaultTheme().Font(s) }
func (panelTheme) Icon(n fyne.ThemeIconName) fyne.Resource { return theme.DefaultTheme().Icon(n) }
func (panelTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameInnerPadding:
		return 7
	case theme.SizeNameInputRadius:
		return 10
	case theme.SizeNameInputBorder:
		// Fyne also uses this width for the text caret.
		return 2
	case theme.SizeNamePadding:
		return 0
	case theme.SizeNameText:
		return 13
	}
	return theme.DefaultTheme().Size(n)
}

type panel struct {
	t      *tray
	app    fyne.App
	win    fyne.Window
	anchor *panelAnchor
	height float32
	styled bool
	open   bool
	// startupUntil is set when the first show restyles the window. That
	// takes focus away, and so can the refocus right after it; neither is
	// a click outside.
	startupUntil time.Time
	// autoHideAt is when losing focus last closed the panel. The tray click
	// that takes focus away still sends its own toggle just afterwards; that
	// toggle must not reopen the panel.
	autoHideAt time.Time

	// tickerMu guards tickerStop. The scan and refresh loops run only while
	// the popover is open; closing it stops them, and revealing it starts
	// them again.
	tickerMu   sync.Mutex
	tickerStop chan struct{}

	// idle quits the process after the popover has been closed long
	// enough. The window is only open for a moment at a time, and while
	// it is hidden it still holds the GUI toolkit's memory (a Fyne window
	// brings the OpenGL driver, fonts and textures with it).
	idle *time.Timer

	release       panelRelease // accessed on the Fyne thread
	picker        *serverPicker
	appEdit       *appRouteEdit
	appDraft      *appRouteDraft
	desktopApps   []desktopApp
	commands      []desktopApp
	desktopSearch *desktopSearch
	appIcons      map[string]fyne.Resource
	prefs         pickerPrefs
	order         []panelOrder // rows stay put while a scan updates them

	mu         sync.Mutex
	results    map[string]engine.PingResult // by group + "\x00" + name
	testDone   chan struct{}                // closed when the active full or partial test finishes
	fullScan   *panelScan
	done       int
	total      int
	speedDone  int
	speedTotal int
	rev        int    // changes whenever a result does
	copiedAddr string // briefly highlights the proxy address that was just copied
	copiedSeq  int
	page       string
	shown      string // what's on screen, to skip rebuilding it
}

// panelScan holds the results eligible for Fastest Available. The displayed
// results also contain latencies from earlier scans and unfinished rechecks.
// The panel mutex guards both.
type panelScan struct {
	cfg      *config.Config
	started  time.Time
	finished time.Time
	results  map[string]engine.PingResult
	sample   chan struct{} // set while an action waits for a usable result
}

func (s *panelScan) usable(cfg *config.Config, now time.Time) bool {
	return s != nil && (s.finished.IsZero() || now.Sub(s.finished) < panelRescan) && reflect.DeepEqual(s.cfg, cfg)
}

func (s *panelScan) wake() {
	if s.sample != nil {
		close(s.sample)
		s.sample = nil
	}
}

func (s *panelScan) pick(entries []config.Entry) (best engine.PingResult, ok, covered bool) {
	speedTest := s.cfg.Ping.DownloadURL != ""
	var candidates, measured []engine.PingResult
	covered = true
	seen := make(map[string]bool, len(entries))
	for _, en := range entries {
		k := pingKey(en.Group, en.Server.Name)
		if seen[k] {
			continue // State.Current resolves a duplicate name to the first entry.
		}
		seen[k] = true
		r, exists := s.results[k]
		if !exists || !reflect.DeepEqual(en.Server, r.Entry.Server) {
			covered = false
			continue
		}
		r.Entry = en
		candidates = append(candidates, r)
		if speedTest && r.Speed > 0 && r.SpeedErr == nil {
			measured = append(measured, r)
		}
	}
	// A finished scan can miss entries added or replaced after it started,
	// but the samples it has are still valid. Pick the best one and let
	// covered tell the caller whether a fresh scan is needed.
	if speedTest {
		if best, ok = pickFastest(measured); ok || s.finished.IsZero() {
			return best, ok, covered
		}
	}
	best, ok = pickFastest(candidates)
	return best, ok, covered
}

const (
	// panelRecheck re-tests the selected and failing servers often, so a
	// transient timeout clears instead of sticking until the next scan.
	panelRecheck = 30 * time.Second
	// panelRecheckMax caps failing servers per recheck: with a large
	// subscription, rechecking every one would be a full scan.
	panelRecheckMax = 16
	// panelRescan is how often every server is tested again.
	panelRescan = 5 * time.Minute
	// panelRefresh is how often the page picks up results from a scan.
	panelRefresh = 2 * time.Second
	// panelToggleGrace covers the gap between the panel losing focus to a
	// tray click and that click's toggle request arriving.
	panelToggleGrace = 500 * time.Millisecond
	// panelStartupGrace covers the first show's restyle, which can take
	// focus away more than once even though the user is still looking at
	// the panel.
	panelStartupGrace = time.Second
	// panelIdleExit quits a hidden panel, so its window and GL resources
	// don't sit in memory for hours. It matches the rescan interval: a
	// panel reopened after this long would have run a full scan anyway,
	// while one reopened sooner stays warm.
	panelIdleExit = panelRescan
)

// Atlas builds replace only the presentation loop. All frontends own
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
	if nativePanel != nil {
		return nativePanel(p, ln)
	}
	return p.runFyne(ln)
}

func (p *panel) runFyne(ln net.Listener) error {
	p.app = app.NewWithID("io.github.knocking4thcylinder.proxy-router")
	p.app.Settings().SetTheme(panelTheme{})
	if icon, err := trayIcons.ReadFile("icons/app.png"); err == nil {
		p.app.SetIcon(fyne.NewStaticResource("proxy-router.png", icon))
	}
	p.win = newPanelWindow(p.app)
	p.win.SetTitle("proxy-router")
	p.win.SetPadded(false)
	p.win.SetFixedSize(true)
	if dw, ok := p.win.(desktop.Window); ok {
		dw.RequestAlwaysOnTop() // stays over the app it controls
		if p.anchor != nil {
			requestPanelPosition(p.win, *p.anchor)
		}
	}
	p.win.Canvas().SetOnTypedKey(p.typedKey)
	// Clicking anywhere outside the popover takes its focus away.
	p.app.Lifecycle().SetOnExitedForeground(p.dismiss)
	p.page = "home"
	p.refresh()
	defer p.stopTickers()
	go p.serve(ln)
	if p.anchor != nil {
		// reveal starts the scan/refresh loops; closing the popover stops
		// them until the next click.
		p.reveal()
		p.app.Run()
		return nil
	}
	p.startTickers()
	p.win.ShowAndRun()
	return nil
}

// startTickers starts the scan and refresh loops. It is idempotent: reveal
// calls it every time the popover opens, and the first call also refreshes
// immediately, so a panel left closed overnight doesn't show old results
// until the first tick.
func (p *panel) startTickers() {
	p.tickerMu.Lock()
	if p.tickerStop != nil {
		p.tickerMu.Unlock()
		return
	}
	stop := make(chan struct{})
	p.tickerStop = stop
	p.tickerMu.Unlock()

	go p.tickerLoop(stop)
	go p.refreshLoop(stop)
	go p.autoTest()
}

// stopTickers stops the loops when the popover closes. A scan already in
// flight finishes; only new ticks are stopped.
func (p *panel) stopTickers() {
	p.tickerMu.Lock()
	defer p.tickerMu.Unlock()
	if p.tickerStop == nil {
		return
	}
	close(p.tickerStop)
	p.tickerStop = nil
}

func (p *panel) tickerLoop(stop <-chan struct{}) {
	t := time.NewTicker(panelRecheck)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			go p.autoTest()
		case <-stop:
			return
		}
	}
}

func (p *panel) refreshLoop(stop <-chan struct{}) {
	t := time.NewTicker(panelRefresh)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			fyne.Do(p.refresh)
		case <-stop:
			return
		}
	}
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

// serve carries the tray's requests: show or toggle the window below the
// icon, or quit with the tray.
func (p *panel) serve(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_ = c.SetDeadline(time.Now().Add(time.Second))
		req, _ := io.ReadAll(io.LimitReader(c, 256))
		_, _ = c.Write([]byte("ok"))
		_ = c.Close()
		cmd, a, hasAnchor := parsePanelRequest(string(req))
		if cmd == "" || cmd == "menu-open" || cmd == "menu-close" {
			continue
		}
		fyne.Do(func() { p.command(cmd, a, hasAnchor) })
	}
}

func (p *panel) command(cmd string, a panelAnchor, hasAnchor bool) {
	if hasAnchor {
		p.anchor = &a
		if p.styled {
			placePanelWindow(a)
		}
	}
	switch cmd {
	case "quit":
		p.cancelIdleExit()
		p.stopTickers()
		p.app.Quit()
	case "hide":
		p.hide()
	case "toggle":
		switch p.toggleAction(time.Now()) {
		case panelToggleHide:
			p.hide()
		case panelToggleShow:
			p.reveal()
		default:
			// This is the tray click that just took focus away: the panel
			// is already closed, and reopening it would flicker.
			p.autoHideAt = time.Time{}
		}
	default:
		p.reveal()
	}
}

// reveal shows the window under the tray icon, styling it as a popover the
// first time. The icon moves as menu bar items come and go, so every show
// takes the fresh anchor.
func (p *panel) reveal() {
	p.cancelIdleExit()
	first := p.anchor != nil && !p.styled
	if p.anchor != nil {
		requestPanelPosition(p.win, *p.anchor)
	}
	if first {
		// The first show restyles the window, which takes focus away
		// once. Arm the grace first: the loss can arrive as early as
		// Show itself.
		p.startupUntil = time.Now().Add(panelStartupGrace)
	}
	p.open = true
	p.autoHideAt = time.Time{}
	p.win.Show()
	if first {
		stylePanelWindow(*p.anchor)
		p.styled = true
		// Removing the title bar changes the content area; size it back
		// and pin the top-left corner before the window is seen moving.
		p.win.Resize(fyne.NewSize(panelWidth, p.height))
		placePanelWindow(*p.anchor)
	}
	p.win.RequestFocus()
	if p.anchor != nil {
		activatePanelWindow()
	}
	p.startTickers()
}

// hide closes the popover without quitting, so the next click is instant.
func (p *panel) hide() {
	p.open = false
	p.startupUntil = time.Time{}
	p.stopTickers()
	p.win.Hide()
	p.scheduleIdleExit()
}

// scheduleIdleExit quits the process after the popover has been hidden for
// panelIdleExit. Revealing it first cancels the timer.
func (p *panel) scheduleIdleExit() {
	p.cancelIdleExit()
	p.idle = time.AfterFunc(panelIdleExit, func() {
		// Check on Fyne's goroutine: the panel may have been revealed
		// after the timer fired but before this callback ran.
		fyne.Do(func() {
			if p.open {
				return
			}
			p.t.mu.Lock()
			busy := p.t.busy != ""
			p.t.mu.Unlock()
			if busy {
				p.scheduleIdleExit()
				return
			}
			p.stopTickers()
			p.app.Quit()
		})
	})
}

func (p *panel) cancelIdleExit() {
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
}

// dismiss closes the popover when it loses focus, the way a menu does.
// Hiding an already closed panel is a no-op, so the window hide can't
// re-enter this callback.
func (p *panel) dismiss() {
	if !p.open {
		return
	}
	if time.Now().Before(p.startupUntil) {
		// The first show's restyle takes focus away, and the refocus can
		// lose it once more. None of that is a click outside, so take the
		// focus back and keep the panel open.
		p.win.RequestFocus()
		if p.anchor != nil {
			activatePanelWindow()
		}
		return
	}
	p.open = false
	p.autoHideAt = time.Now()
	p.stopTickers()
	p.win.Hide()
	p.scheduleIdleExit()
}

// panelToggle is what a click on the tray icon should do to the panel.
type panelToggle int

const (
	panelToggleShow panelToggle = iota
	panelToggleHide
	panelToggleIgnore
)

// toggleAction decides what a tray click does. The click that takes focus
// away from the panel also sends its own toggle just afterwards, so a toggle
// arriving right after dismiss() is that same click, not a new one.
func (p *panel) toggleAction(now time.Time) panelToggle {
	switch {
	case p.open:
		return panelToggleHide
	case now.Sub(p.autoHideAt) < panelToggleGrace:
		return panelToggleIgnore
	default:
		return panelToggleShow
	}
}

// panelAvailable says whether this build has the control window.
func panelAvailable() bool { return true }

func (p *panel) typedKey(k *fyne.KeyEvent) {
	if k.Name == fyne.KeyEscape {
		if p.picker != nil && p.picker.search.Text != "" {
			p.picker.search.SetText("")
			if p.win != nil {
				p.win.Canvas().Focus(p.picker.search)
			}
		} else if p.page != "home" {
			p.back()
		} else {
			p.hide()
		}
	}
}

func (p *panel) back() {
	if p.page == "appServer" && p.appDraft != nil {
		p.show("customApp")
		return
	}
	if p.page == "appServer" || p.page == "customApp" {
		p.show("apps")
		return
	}
	p.show("home")
}

func (p *panel) show(page string) {
	if page == "customApp" && p.appDraft == nil {
		p.appDraft = &appRouteDraft{kind: processMatch}
	} else if page != "appServer" && page != "customApp" {
		p.appDraft = nil
	}
	if page != "appServer" {
		p.appEdit = nil
	}
	if page != p.page {
		// A fresh visit to the servers page starts at the top, and a scan
		// that was running elsewhere doesn't freeze its rows.
		p.win.Canvas().Unfocus()
		p.picker = nil
		p.order = nil
	}
	p.desktopSearch = nil
	p.page = page
	p.shown = ""
	p.refresh()
}

// refresh rebuilds the page when anything on it changed.
func (p *panel) refresh() {
	// Keep the entry and its keyboard focus across scan updates.
	if p.page == "customApp" && p.shown != "" {
		return
	}
	m := p.t.model()
	if p.page == "settings" && m.autoUpdate && !m.busy && p.release.due() {
		p.checkRelease()
	}
	st, live := readRunStatus(p.t.dir)
	var obj fyne.CanvasObject
	var key string
	p.mu.Lock()
	key = fmt.Sprintf("%s|%#v|%v|%d|%d|%v|%d|%s", p.page, m, st, len(p.results), p.done, p.testDone != nil, p.rev, p.copiedAddr)
	p.mu.Unlock()
	if p.page == "home" && live {
		key += "|" + uptime(st.Started)
	}
	if p.page == "apps" {
		key = fmt.Sprintf("apps|%t|%v|%s", m.tun, st, modTimes([]string{filepath.Join(p.t.dir, config.AppRoutesFile), filepath.Join(p.t.dir, "state.json")}))
	}
	if key == p.shown {
		return
	}
	p.shown = key
	switch p.page {
	case "apps":
		obj = p.appRoutes(m.tun, st)
	case "customApp":
		obj = p.customApp()
	case "servers", "appServer":
		if p.picker != nil {
			p.picker.update(m)
			return
		}
		p.picker = p.newPicker(m)
		obj = p.picker.root
	case "settings":
		obj = p.settings(m)
	default:
		obj = p.home(m, st, live)
	}
	p.win.SetContent(obj)
	oldHeight := p.height
	p.height = obj.MinSize().Height
	// Result polling can rebuild the page without changing its dimensions.
	// Avoid issuing a native resize in that case, since GLFW/AppKit may
	// briefly redraw the popover while the user is interacting with it.
	if oldHeight != p.height {
		p.win.Resize(fyne.NewSize(panelWidth, p.height))
	}
	if p.picker != nil {
		p.win.Canvas().Focus(p.picker.search)
	} else if p.desktopSearch != nil {
		p.win.Canvas().Focus(p.desktopSearch)
	}
	if p.styled && p.anchor != nil {
		placePanelWindow(*p.anchor)
	}
}

// ping tests every server, updating the page as results come in.
func (p *panel) ping() {
	e, err := loadFromDir(p.t.dir)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if entries := e.state.Entries(); p.testDone == nil && len(entries) > 0 {
		p.startTest(e, entries, true)
	}
}

// autoTest runs on a timer: a full scan now and then, and cheap rechecks of
// the selected and failing servers in between.
func (p *panel) autoTest() {
	e, err := loadFromDir(p.t.dir)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entries := e.state.Entries()
	if p.testDone != nil || len(entries) == 0 {
		return
	}
	p.seedScanFromCache(e)
	covered := false
	if p.fullScan.usable(e.cfg, time.Now()) {
		_, _, covered = p.fullScan.pick(entries)
	}
	if !covered {
		p.startTest(e, entries, true)
		return
	}
	var recheck, failed []config.Entry
	for _, en := range entries {
		selected := e.state.Selected != nil && en.Group == e.state.Selected.Group && en.Server.Name == e.state.Selected.Name
		r, ok := p.results[pingKey(en.Group, en.Server.Name)]
		switch {
		case selected:
			recheck = append(recheck, en)
		case ok && (r.Err != nil || r.SpeedErr != nil) && len(failed) < panelRecheckMax:
			failed = append(failed, en)
		}
	}
	if len(recheck)+len(failed) > 0 {
		p.startTest(e, append(recheck, failed...), false)
	}
}

// startTest reserves the scanner with p.mu held so the startup refresh and
// the Fastest Available action can share the same full scan.
func (p *panel) startTest(e *env, entries []config.Entry, full bool) {
	p.testDone = make(chan struct{})
	var scan *panelScan
	if full {
		scan = &panelScan{
			cfg:     e.cfg,
			started: time.Now(),
			results: make(map[string]engine.PingResult, len(entries)),
		}
		p.fullScan = scan
	}
	p.done, p.total = 0, len(entries)
	p.speedDone, p.speedTotal = 0, 0
	if p.results == nil {
		p.results = map[string]engine.PingResult{}
	}
	for _, en := range entries {
		k := pingKey(en.Group, en.Server.Name)
		r, ok := p.results[k]
		if !ok || !reflect.DeepEqual(en.Server, r.Entry.Server) {
			delete(p.results, k)
			continue
		}
		r.Entry = en
		r.Speed, r.SpeedErr = 0, nil
		p.results[k] = r
	}
	p.rev++
	go p.test(e, entries, scan)
}

// test keeps the list up to date while the full scan runs to exhaustion.
func (p *panel) test(e *env, entries []config.Entry, scan *panelScan) {
	o, _ := e.pingOptions(16)
	o.OnProgress = func(u engine.PingProgress) {
		p.testProgress(e.cfg, scan, u)
	}
	engine.Ping(context.Background(), entries, o)
	p.finishTest(scan)
}

func (p *panel) finishTest(scan *panelScan) {
	p.mu.Lock()
	if scan != nil {
		scan.finished = time.Now()
		scan.wake()
		// Share the finished scan with CLI runs through the ping cache.
		// savePingCache documents the last-writer race with a CLI scan.
		p.saveScanCache(scan)
	}
	close(p.testDone)
	p.testDone = nil
	p.rev++
	p.mu.Unlock()
	p.queueRefresh()
}

// saveScanCache records a full scan's definitive results in the ping cache.
func (p *panel) saveScanCache(scan *panelScan) {
	speedTest := scan.cfg != nil && scan.cfg.Ping.DownloadURL != ""
	records := make(map[string]pingCacheRecord, len(scan.results))
	for k, r := range scan.results {
		if cacheableResult(r, speedTest) {
			records[k] = cacheRecord(r, time.Now())
		}
	}
	savePingCache(p.t.dir, records)
}

// seedScanFromCache fills an empty fullScan from the ping cache, so a
// relaunched panel is instantly useful instead of rescanning. Only fresh
// records for the current servers act as samples; pick()'s identity and
// coverage checks then apply as usual.
func (p *panel) seedScanFromCache(e *env) {
	if p.fullScan != nil {
		return
	}
	cache := loadPingCache(p.t.dir)
	if len(cache.Records) == 0 || cache.At.IsZero() {
		return
	}
	now := time.Now()
	scan := &panelScan{cfg: e.cfg, started: now, finished: cache.At, results: make(map[string]engine.PingResult, len(cache.Records))}
	for _, en := range e.state.Entries() {
		rec, ok := cache.Records[pingKey(en.Group, en.Server.Name)]
		if !ok || rec.Server != serverFingerprint(en.Server) || now.Sub(rec.At) >= panelRescan {
			continue
		}
		scan.results[pingKey(en.Group, en.Server.Name)] = cacheResult(en, rec)
	}
	p.fullScan = scan
	// A warm start may only recheck the selected server. Keep the rest of
	// the catalog visible without sharing the mutable scan map.
	p.results = maps.Clone(scan.results)
	p.rev++
}

func (p *panel) testProgress(cfg *config.Config, scan *panelScan, u engine.PingProgress) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := u.Result
	k := pingKey(r.Entry.Group, r.Entry.Server.Name)
	p.results[k] = r
	p.speedTotal = u.SpeedTotal
	if u.Phase == engine.PhaseSpeed {
		p.speedDone = u.Completed
	} else if u.EntryDone {
		p.done++
	}
	p.rev++

	speedTest := cfg.Ping.DownloadURL != ""
	if scan != nil {
		old, exists := scan.results[k]
		if (u.EntryDone || u.Phase == engine.PhaseSpeed) && (!exists || old.Entry.Index >= r.Entry.Index) {
			scan.results[k] = r
			if r.Err == nil && (!speedTest || r.Speed > 0 && r.SpeedErr == nil) {
				scan.wake()
			}
		}
	} else if full := p.fullScan; full.usable(cfg, time.Now()) {
		// An unfinished recheck leaves the previous sample in place. A
		// definitive result supersedes it without extending its freshness.
		final := u.Phase == engine.PhaseSpeed || u.EntryDone && (!speedTest || r.Err != nil)
		if old, ok := full.results[k]; ok && final && reflect.DeepEqual(r.Entry.Server, old.Entry.Server) {
			full.results[k] = r
		}
	}
}

func (p *panel) queueRefresh() {
	if p.win != nil {
		fyne.Do(p.refresh)
	}
}

const panelFastestAction = "Testing servers…"

func (p *panel) selectMatching(allowed map[string]bool, group string) {
	if !p.t.beginAction(panelFastestAction) {
		return
	}
	p.queueRefresh()
	go func() {
		defer func() {
			p.t.endAction()
			p.queueRefresh()
		}()
		best, err := p.useMatching(allowed, group)
		if err != nil {
			p.t.actionFailed(panelFastestAction, err.Error(), err)
			return
		}
		if p.win != nil {
			fyne.Do(func() {
				p.prefs.remember(serverID{best.Entry.Group, best.Entry.Server.Name})
				p.savePrefs()
			})
		}
		msg := fmt.Sprintf("fastest: %s (%s)", clean(best.Entry.String()), pingSummary(best))
		fmt.Fprintln(os.Stderr, msg)
		notify("proxy-router", msg)
	}()
}

func (p *panel) useMatching(allowed map[string]bool, group string) (engine.PingResult, error) {
	for {
		// Re-read state after each wait so the choice uses current server
		// identities and saving it preserves recent state changes.
		e, err := loadFromDir(p.t.dir)
		if err != nil {
			return engine.PingResult{}, err
		}
		entries := e.state.Entries()
		if len(entries) == 0 {
			return engine.PingResult{}, errors.New("no servers to test")
		}

		p.mu.Lock()
		now := time.Now()
		p.seedScanFromCache(e)
		scan := p.fullScan
		if scan.usable(e.cfg, now) {
			if delay := scan.started.Add(fastestScanBudget).Sub(now); scan.finished.IsZero() && delay > 0 {
				done := p.testDone
				p.mu.Unlock()
				timer := time.NewTimer(delay)
				select {
				case <-done:
				case <-timer.C:
				}
				timer.Stop()
				continue
			}
			candidates := entries
			if allowed != nil {
				candidates = nil
				for _, en := range entries {
					if allowed[pingKey(en.Group, en.Server.Name)] {
						candidates = append(candidates, en)
					}
				}
				if len(candidates) == 0 {
					p.mu.Unlock()
					return engine.PingResult{}, errors.New("no matching servers remain")
				}
			}
			best, found, covered := scan.pick(candidates)
			if found {
				p.mu.Unlock()
				e.state.SelectAuto(best.Entry, group)
				return best, e.state.Save()
			}
			if scan.finished.IsZero() {
				// The budget passed without a usable sample. Wait for the
				// next good one or for the exhaustive scan to finish.
				scan.sample = make(chan struct{})
				sample := scan.sample
				p.mu.Unlock()
				<-sample
				continue
			}
			if covered {
				p.mu.Unlock()
				return engine.PingResult{}, errors.New("no server responded")
			}
		}
		if p.testDone == nil {
			p.startTest(e, entries, true)
			p.mu.Unlock()
			continue
		}
		done := p.testDone
		p.mu.Unlock()
		<-done
	}
}

func (p *panel) result(group, name string) (engine.PingResult, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.results[pingKey(group, name)]
	return r, ok
}

// ---- home ----

// actionErrBanner is the tray's last failed action. Notifications are easy
// to miss, and the window is where the user looks when a button did
// nothing; tapping the banner opens the log with the full command output.
func (p *panel) actionErrBanner(m trayModel) fyne.CanvasObject {
	text := container.NewVBox(
		txt("Last action failed", 12, pWarn, true, false),
		fitText(firstLine(m.actionErr), 210, 11.5, pMute, false),
	)
	left := container.NewHBox(container.NewVBox(layout.NewSpacer(), txt("⚠", 15, pWarn, true, false), layout.NewSpacer()), gap(9), text)
	row := container.NewBorder(nil, nil, left, txt("Log ›", 11.5, pAccInk, false, false))
	return newTap(rounded(pCard, pLine, 9, pad(9, 9, 10, 10, row)), func() {
		openText(filepath.Join(p.t.dir, "panel.log"))
	})
}

// latency shows a server's test result: its speed over its latency, what's
// wrong, or nothing before it's tested.
func (p *panel) latency(group, name string, size float32) fyne.CanvasObject {
	r, ok := p.result(group, name)
	switch {
	case !ok:
		return txt("…", size, pDim, false, true)
	case r.Err != nil:
		return txt(failure(r.Err), size-.5, pBad, false, true)
	}
	lat := container.NewHBox(
		container.NewVBox(layout.NewSpacer(), dot(p.latencyColor(r.Latency), 7), layout.NewSpacer()),
		gap(5),
		txt(fmt.Sprintf("%d ms", r.Latency.Milliseconds()), size, pText, false, true),
	)
	switch {
	case r.Speed > 0:
		return container.NewVBox(txt(speedText(r.Speed), size-.5, speedColor(r.Speed), false, true), lat)
	case r.SpeedErr != nil:
		return container.NewVBox(txt(speedNote(r.SpeedErr), size-.5, pBad, false, true), lat)
	}
	return lat
}

func (p *panel) modeSwitch(m trayModel) fyne.CanvasObject {
	opt := func(label string, tun bool) fyne.CanvasObject {
		on := m.tun == tun
		bg, fg := pNone, pMute
		if on {
			bg, fg = pAccSoft, pAccInk
		}
		return newTap(rounded(bg, pNone, 7, pad(10, 10, 0, 0, container.NewCenter(txt(label, 12, fg, false, false)))), func() {
			if on || m.busy || m.configErr != "" {
				return
			}
			if m.connected {
				p.t.run("Switching mode…", true, "start", modeFlag(tun))
				p.refresh()
				return
			}
			if err := savePanelMode(p.t.dir, tun); err != nil {
				p.t.actionFailed("Switching mode", err.Error(), err)
			}
			p.refresh()
		})
	}
	return container.NewGridWithColumns(2, opt("Proxy", false), opt("All traffic", true))
}

// switches lists auto-switching's recent moves, from the log. The header
// row doubles as the switch: tapping it toggles auto-switching on or off
// for the selected server.
func (p *panel) switches(m trayModel) fyne.CanvasObject {
	on := m.auto || m.autoSet
	sub := "Fail over if the current server stalls."
	if m.selName == "" {
		sub = "Choose a server to enable auto-switch."
	}
	icon := panelGlyph("switch", "M3 7h17l-4-4m4 14H3l4 4", pMute, 17)
	head := settingsContent(icon, "Auto-switch", sub, toggleSwitch(on))
	if m.selName != "" && !m.busy {
		head = newTap(head, func() { p.toggleAuto(!on) })
	}
	rows := []fyne.CanvasObject{head}
	sw := readSwitches(logPath(p.t.dir), 2)
	if len(sw) > 0 {
		rows = append(rows, gap(8), hline(), gap(6))
		for _, s := range sw {
			rows = append(rows, container.NewHBox(txt(s.at, 11, pDim, false, true), gap(8), fitText(s.from, 84, 11.5, pText, false), gap(4), txt("stalled →", 11, pBad, false, false), gap(4), fitText(s.to, 84, 11.5, pText, false)))
		}
	}
	return container.NewVBox(rows...)
}

// toggleAuto turns auto-switching on or off for the selected server. A
// running service picks the change up from state.json.
func (p *panel) toggleAuto(on bool) {
	e, err := loadFromDir(p.t.dir)
	if err == nil && e.state.Selected == nil {
		err = errors.New("choose a server first")
	}
	if err == nil {
		sel := *e.state.Selected
		sel.Auto = on
		e.state.Selected = &sel
		err = e.state.Save()
	}
	if err != nil {
		notify("Couldn't change auto-switching", err.Error())
		return
	}
	p.shown = ""
	p.refresh()
}

type panelSwitch struct{ at, from, to string }

// switchCache keeps the last read of the log. The panel refreshes every
// two seconds, and the service log can be ten megabytes; re-reading and
// re-splitting it each time was a steady stream of garbage.
var switchCache struct {
	mu   sync.Mutex
	path string
	size int64
	mod  time.Time
	n    int
	out  []panelSwitch
}

// readSwitches finds the last n "auto-switch: X stopped working;
// switching to Y" lines in a log. It reads only the tail of a large log,
// and reuses the last result while the file is unchanged.
func readSwitches(path string, n int) []panelSwitch {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	switchCache.mu.Lock()
	if switchCache.path == path && switchCache.size == fi.Size() &&
		switchCache.mod.Equal(fi.ModTime()) && switchCache.n == n {
		out := switchCache.out
		switchCache.mu.Unlock()
		return out
	}
	switchCache.mu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	// Auto-switch lines are recent; 256 KB is plenty for the last two,
	// and stops a 10 MB log from being read every refresh.
	const tail = 256 << 10
	start := max(fi.Size()-tail, 0)
	buf := make([]byte, fi.Size()-start)
	read, _ := f.ReadAt(buf, start)
	buf = buf[:read]
	if start > 0 {
		// Drop the partial first line.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		} else {
			buf = nil
		}
	}
	var out []panelSwitch
	for _, line := range strings.Split(string(buf), "\n") {
		at, rest, ok := strings.Cut(line, " auto-switch: ")
		if !ok {
			continue
		}
		from, rest, ok := strings.Cut(rest, " stopped working; switching to ")
		if !ok {
			continue
		}
		to, _, _ := strings.Cut(rest, " (")
		short := func(s string) string { // "#3 group/name"
			if _, s2, ok := strings.Cut(s, " "); ok && strings.HasPrefix(s, "#") {
				s = s2
			}
			if _, s2, ok := strings.Cut(s, "/"); ok {
				s = s2
			}
			_, s = splitFlag(s)
			s, _, _ = cutLast(s, "|")
			return s
		}
		if len(at) > 5 {
			at = at[:5]
		}
		out = append(out, panelSwitch{at, short(from), short(to)})
	}
	slices.Reverse(out)
	out = out[:min(n, len(out))]

	switchCache.mu.Lock()
	switchCache.path, switchCache.size, switchCache.mod = path, fi.Size(), fi.ModTime()
	switchCache.n, switchCache.out = n, out
	switchCache.mu.Unlock()
	return out
}

// ---- servers ----

type panelCountry struct {
	trayCountry
	working, tested int
	best            engine.PingResult

	selected bool
}

// panelOrder is one row's place in the servers list. While a scan runs the
// page reuses it instead of re-sorting rows out from under the cursor.
type panelOrder struct {
	key string
	ok  bool // which side of the working/not responding split it was on
}

func countryKey(c trayCountry) string { return c.flag + "\x00" + c.name }

// countryOrder records the order rows were last shown in.
func countryOrder(ok, dead []panelCountry) []panelOrder {
	order := make([]panelOrder, 0, len(ok)+len(dead))
	for _, c := range ok {
		order = append(order, panelOrder{key: countryKey(c.trayCountry), ok: true})
	}
	for _, c := range dead {
		order = append(order, panelOrder{key: countryKey(c.trayCountry)})
	}
	return order
}

// freezeCountries puts rows back in their recorded order, keeping each on
// its old side of the split so it can't jump to the footer mid-scan.
// Countries that appeared since the order was recorded go at the end.
func freezeCountries(order []panelOrder, ok, dead []panelCountry) ([]panelCountry, []panelCountry) {
	byKey := make(map[string]panelCountry, len(ok)+len(dead))
	for _, c := range ok {
		byKey[countryKey(c.trayCountry)] = c
	}
	for _, c := range dead {
		byKey[countryKey(c.trayCountry)] = c
	}
	var frozenOK, frozenDead []panelCountry
	for _, o := range order {
		c, found := byKey[o.key]
		if !found {
			continue
		}
		delete(byKey, o.key)
		if o.ok {
			frozenOK = append(frozenOK, c)
		} else {
			frozenDead = append(frozenDead, c)
		}
	}
	for _, c := range ok {
		if _, found := byKey[countryKey(c.trayCountry)]; found {
			frozenOK = append(frozenOK, c)
		}
	}
	for _, c := range dead {
		if _, found := byKey[countryKey(c.trayCountry)]; found {
			frozenDead = append(frozenDead, c)
		}
	}
	return frozenOK, frozenDead
}

// scanNote is the servers header's progress text. Downloads overlap the
// remaining latency probes, and their total only covers servers found
// reachable so far, so keep both counts visible during a scan.
func scanNote(testing bool, done, total, speedDone, speedTotal int, at time.Time) string {
	if !testing {
		if at.IsZero() {
			return "Test servers ↻"
		}
		return "tested " + panelAgo(at) + " · ↻"
	}
	switch {
	case speedTotal == 0:
		return fmt.Sprintf("testing %d/%d…", done, total)
	case done < total:
		return fmt.Sprintf("%d/%d · speeds %d/%d…", done, total, speedDone, speedTotal)
	default:
		return fmt.Sprintf("speeds %d/%d…", speedDone, speedTotal)
	}
}

func panelAgo(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	if d < time.Minute {
		return "just now"
	}
	return fmt.Sprintf("%d min ago", int(d.Minutes()))
}

func failure(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "stall"):
		return "stalls"
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return "timeout"
	}
	return "fails"
}

// speedNote is speedFailure for a narrow row: a failed speed test must not
// read like the server itself timed out, and the reason has to fit.
func speedNote(err error) string {
	switch {
	case errors.Is(err, engine.ErrStalled):
		return "stalled"
	case errors.Is(err, engine.ErrTooSlow):
		return "too slow"
	}
	return "no speed"
}

// latencyColor rates a latency against the fastest working server's:
// real delay through a proxy depends so much on the network that fixed
// thresholds paint everything one color.
func (p *panel) latencyColor(d time.Duration) color.Color {
	p.mu.Lock()
	var best time.Duration
	for _, r := range p.results {
		if r.Err == nil && (best == 0 || r.Latency < best) {
			best = r.Latency
		}
	}
	p.mu.Unlock()
	switch {
	case best == 0 || d <= best*3/2:
		return pGood
	case d <= best*3:
		return pWarn
	}
	return pBad
}

// speedColor rates a measured speed in absolute terms: 2 Mbit/s carries
// ordinary traffic, and under half a megabit is painful.
func speedColor(bps float64) color.Color {
	switch {
	case bps >= 2e6/8:
		return pGood
	case bps >= 0.5e6/8:
		return pWarn
	}
	return pBad
}

func txt(s string, size float32, c color.Color, bold, mono bool) *canvas.Text {
	t := canvas.NewText(s, c)
	t.TextSize = size
	t.TextStyle = fyne.TextStyle{Bold: bold, Monospace: mono}
	return t
}

func gap(n float32) fyne.CanvasObject {
	r := canvas.NewRectangle(pNone)
	r.SetMinSize(fyne.NewSize(n, n))
	return r
}

func hline() fyne.CanvasObject {
	r := canvas.NewRectangle(pLine)
	r.SetMinSize(fyne.NewSize(1, 1))
	return r
}

func dot(c color.Color, size float32) fyne.CanvasObject {
	d := canvas.NewCircle(c)
	return container.NewGridWrap(fyne.NewSize(size, size), d)
}

func pad(t, b, l, r float32, o fyne.CanvasObject) fyne.CanvasObject {
	return container.New(layout.NewCustomPaddedLayout(t, b, l, r), o)
}

func rounded(fill, stroke color.Color, radius float32, content fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(fill)
	bg.CornerRadius = radius
	if stroke != pNone {
		bg.StrokeColor, bg.StrokeWidth = stroke, 1
	}
	return container.NewStack(bg, content)
}

// toggleSwitch is the small on/off control for a row's right edge: a
// rounded track whose knob slides right when it's on.
func toggleSwitch(on bool) fyne.CanvasObject {
	const w, h, k = float32(32), float32(18), float32(14)
	track := canvas.NewRectangle(pSeg)
	track.CornerRadius = h / 2
	track.StrokeColor, track.StrokeWidth = pLine, 1
	if on {
		track.FillColor = pAcc
	}
	track.Resize(fyne.NewSize(w, h))
	knob := canvas.NewCircle(pText)
	knob.Resize(fyne.NewSize(k, k))
	x := float32(2)
	if on {
		x = w - k - 2
	}
	knob.Move(fyne.NewPos(x, (h-k)/2))
	return container.NewGridWrap(fyne.NewSize(w, h), container.NewWithoutLayout(track, knob))
}

func button(label string, fg color.Color, f func()) fyne.CanvasObject {
	return newTap(rounded(pCard, pLine, 9, pad(8, 8, 10, 10, container.NewCenter(fitText(label, 285, 12, fg, false)))), f)
}

func imageBytes(b []byte, size float32) fyne.CanvasObject {
	img := canvas.NewImageFromResource(fyne.NewStaticResource(fmt.Sprintf("img%d", len(b)), b))
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(size, size))
	return img
}

func iconImage(name string, size float32) fyne.CanvasObject {
	b, _ := trayIcons.ReadFile(name)
	return imageBytes(b, size)
}

func imageOf(r fyne.Resource, size float32) fyne.CanvasObject {
	return tintedIcon(r, theme.ColorNameDisabled, size)
}

func tintedIcon(r fyne.Resource, colorName fyne.ThemeColorName, size float32) fyne.CanvasObject {
	img := canvas.NewImageFromResource(theme.NewColoredResource(r, colorName))
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(size, size))
	return img
}

// tap makes anything clickable.
type tap struct {
	widget.BaseWidget
	obj fyne.CanvasObject
	f   func()
}

func newTap(obj fyne.CanvasObject, f func()) *tap {
	t := &tap{obj: obj, f: f}
	t.ExtendBaseWidget(t)
	return t
}

func (t *tap) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(t.obj) }
func (t *tap) Tapped(*fyne.PointEvent)             { t.f() }
func (t *tap) Cursor() desktop.Cursor              { return desktop.PointerCursor }

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/engine"
	"github.com/knocking4thcylinder/proxy-router/internal/netif"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
	"github.com/knocking4thcylinder/proxy-router/internal/subscription"
	"github.com/knocking4thcylinder/proxy-router/internal/tun"
)

func addCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <link>... | -",
		Short: "Add servers from share links (vless://, vmess://, ss://, ...); '-' reads stdin",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := load()
			if err != nil {
				return err
			}
			text := strings.Join(args, "\n")
			if len(args) == 1 && args[0] == "-" {
				data, err := io.ReadAll(bufio.NewReader(os.Stdin))
				if err != nil {
					return err
				}
				text = string(data)
			}
			servers, errs := share.ParseLinks(text)
			if strings.HasPrefix(strings.TrimSpace(text), "{") || strings.HasPrefix(strings.TrimSpace(text), "[") {
				servers, errs = share.ParseXrayJSON([]byte(text))
			}
			subscription.CleanServers(servers)
			for _, err := range errs {
				fmt.Fprintf(os.Stderr, "skipped: %s\n", clean(err.Error()))
			}
			if len(servers) == 0 {
				return fmt.Errorf("no servers added")
			}
			for _, s := range servers {
				s.Name = uniqueName(e.state.Manual, s.Name)
				e.state.Manual = append(e.state.Manual, s)
				for _, w := range s.Warnings {
					fmt.Fprintf(os.Stderr, "warning: %s: %s\n", s.Name, w)
				}
			}
			if _, ok := e.state.Current(); !ok {
				for _, entry := range e.state.Entries() {
					if entry.Group == config.ManualGroup {
						e.state.Select(entry)
						break
					}
				}
			}
			if err := e.state.Save(); err != nil {
				return err
			}
			fmt.Printf("added %d server(s)\n", len(servers))
			return nil
		},
	}
}

func uniqueName(existing []*share.Server, name string) string {
	taken := func(n string) bool {
		return slices.ContainsFunc(existing, func(s *share.Server) bool { return s.Name == n })
	}
	out := name
	for i := 2; taken(out); i++ {
		out = fmt.Sprintf("%s (%d)", name, i)
	}
	return out
}

func removeCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "remove <server>",
		Aliases:           []string{"rm"},
		Short:             "Remove a manually added server (use `sub remove` for subscriptions)",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeManualServer,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := load()
			if err != nil {
				return err
			}
			entry, err := e.state.Find(args[0])
			if err != nil {
				return err
			}
			if entry.Group != config.ManualGroup {
				return fmt.Errorf("%s comes from subscription %q; remove the subscription instead", entry, entry.Group)
			}
			if cur, ok := e.state.Current(); ok && cur.Group == entry.Group && cur.Server == entry.Server {
				e.state.Selected = nil
			}
			e.state.Manual = slices.DeleteFunc(e.state.Manual, func(s *share.Server) bool { return s == entry.Server })
			if err := e.state.Save(); err != nil {
				return err
			}
			fmt.Printf("removed %s\n", clean(entry.String()))
			return nil
		},
	}
}

func listCmd() *cobra.Command {
	var group string
	var verbose bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls", "servers"},
		Short:   "List servers (* marks the selected one)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := load()
			if err != nil {
				return err
			}
			entries, err := e.state.GroupEntries(group)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				fmt.Println("no servers; add a subscription with `proxy-router sub add <url>` or a link with `proxy-router add <link>`")
				return nil
			}
			cur, _ := e.state.Current()
			return writeServerList(cmd.OutOrStdout(), entries, cur.Index, verbose)
		},
	}
	cmd.Flags().StringVarP(&group, "group", "g", "", "only list this subscription (or manual)")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "show server warnings")
	_ = cmd.RegisterFlagCompletionFunc("group", completeGroups)
	return cmd
}

func writeServerList(w io.Writer, entries []config.Entry, current int, verbose bool) error {
	for start := 0; start < len(entries); {
		end := start + 1
		for end < len(entries) && entries[end].Group == entries[start].Group {
			end++
		}
		if start > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "%s (%d servers)\n", clean(entries[start].Group), end-start)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "\t#\tNAME\tPROTOCOL\tADDRESS")
		for _, en := range entries[start:end] {
			mark := ""
			if en.Index == current {
				mark = "*"
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\n", mark, en.Index, clean(en.Server.Name), clean(describe(en.Server)), clean(address(en.Server)))
			if verbose {
				for _, warning := range en.Server.Warnings {
					fmt.Fprintf(tw, "\t\t  ! %s\n", clean(warning))
				}
			}
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		start = end
	}
	return nil
}

// describe summarises protocol/transport/security, e.g. "vless+xhttp+reality".
func describe(s *share.Server) string {
	if s.Pool != nil {
		return fmt.Sprintf("pool of %d", len(s.Pool.Members))
	}
	parts := []string{s.Protocol}
	var ob struct {
		StreamSettings struct {
			Network  string `json:"network"`
			Security string `json:"security"`
		} `json:"streamSettings"`
	}
	if err := json.Unmarshal(s.Outbound, &ob); err == nil {
		if n := ob.StreamSettings.Network; n != "" && n != "raw" && n != "tcp" && n != "hysteria" {
			parts = append(parts, n)
		}
		if sec := ob.StreamSettings.Security; sec != "" && sec != "none" && s.Protocol != "hysteria" {
			parts = append(parts, sec)
		}
	}
	return strings.Join(parts, "+")
}

func address(s *share.Server) string {
	if s.Port == 0 {
		return s.Address
	}
	if strings.Contains(s.Address, ":") {
		return fmt.Sprintf("[%s]:%d", s.Address, s.Port)
	}
	return fmt.Sprintf("%s:%d", s.Address, s.Port)
}

const fastestScanBudget = 10 * time.Second

func useCmd() *cobra.Command {
	var fastest, exhaustive bool
	var group string
	cmd := &cobra.Command{
		Use:   "use <server> | --fastest [--exhaustive]",
		Short: "Select the server used by the \"proxy\" outbound (index, name, or group/name)",
		Long: `Select the server used by the "proxy" outbound.

<server> can be the index from "list", the exact name, "group/name", or a
unique part of the name. A running "proxy-router run" switches automatically.

--fastest picks the best measured download speed after about 10 seconds,
or sooner if all tests finish. Results from the last 5 minutes are reused
without retesting, and the rest are probed previously-fastest first, so
repeated runs cover more of the list. If nothing is measurable, it gives up
after about 20 seconds; add --exhaustive to wait for every test.
With ping.download_url disabled, it uses latency.

A running proxy-router watches its connections to the selected server
(auto_switch in config.yaml). When the server stops carrying traffic, it
moves to the fastest working one, within --group if given. Selecting a
server by name turns this off.`,
		ValidArgsFunction: completeSelectedServer,
		RunE: func(cmd *cobra.Command, args []string) error {
			if exhaustive && !fastest {
				return fmt.Errorf("--exhaustive requires --fastest")
			}
			ctx := cmd.Context()
			if err := ctx.Err(); err != nil {
				return err
			}
			e, err := load()
			if err != nil {
				return err
			}
			var entry config.Entry
			var best engine.PingResult
			switch {
			case fastest:
				if len(args) > 0 {
					return fmt.Errorf("--fastest takes no server argument")
				}
				entries, err := e.state.GroupEntries(group)
				if err != nil {
					return err
				}
				if len(entries) == 0 {
					return fmt.Errorf("no servers to test")
				}
				opts, note := e.pingOptions(16)
				if note != "" {
					fmt.Fprintln(os.Stderr, note)
				}
				budget := fastestScanBudget
				// --exhaustive retests everything; otherwise reuse what
				// the ping cache already covers and probe the rest.
				plan := fastestPlan{probe: entries, total: len(entries)}
				if exhaustive {
					budget = 0
					fmt.Fprintf(os.Stderr, "testing %d servers...\n", len(entries))
				} else {
					cache := loadPingCache(e.cfg.Dir())
					plan = planFastest(entries, cache, time.Now(), opts.DownloadURL != "")
					if len(plan.probe) == 0 {
						// Every entry was measured within the reuse
						// window; pick without probing again.
						var ok bool
						best, ok = pickFastest(plan.seed)
						if !ok {
							return fmt.Errorf("no server responded")
						}
						k := pingKey(best.Entry.Group, best.Entry.Server.Name)
						fmt.Fprintf(os.Stderr, "picked from a recent scan (%s); use --exhaustive to retest\n", scanAgo(time.Since(cache.Records[k].At)))
					} else {
						if len(plan.probe) < len(entries) {
							fmt.Fprintf(os.Stderr, "testing %d of %d servers...\n", len(plan.probe), len(entries))
						} else {
							fmt.Fprintf(os.Stderr, "testing %d servers...\n", len(entries))
						}
					}
				}
				if best.Entry.Server == nil {
					var ok bool
					var scanErr error
					best, ok, scanErr = scanFastest(ctx, plan, opts, budget, e.cfg.Dir(), os.Stderr)
					if err := ctx.Err(); err != nil {
						return err
					}
					if scanErr != nil {
						return scanErr
					}
					if !ok {
						return fmt.Errorf("no server responded")
					}
				}
				// The scan may have outlasted a subscription refresh. Save
				// against the latest state and resolve the winner's new index.
				e.state, err = config.LoadState(e.cfg.Dir())
				if err != nil {
					return err
				}
				entry, err = currentScanWinner(e.state, best.Entry)
				if err != nil {
					return err
				}
			case len(args) == 1:
				if entry, err = e.state.FindInGroup(args[0], group); err != nil {
					return err
				}
			default:
				return fmt.Errorf("give a server or --fastest")
			}
			if fastest {
				e.state.SelectAuto(entry, group)
			} else {
				e.state.Select(entry)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := e.state.Save(); err != nil {
				return err
			}
			if fastest {
				fmt.Fprintf(cmd.OutOrStdout(), "fastest: %s (%s)\n", clean(entry.String()), pingSummary(best))
			}
			fmt.Printf("using %s\n", clean(entry.String()))
			if fastest && e.cfg.AutoSwitch.Enabled && e.cfg.Ping.DownloadURL != "" && entry.Server.Pool == nil {
				fmt.Printf("while running, proxy-router checks it %s and switches to the fastest working server if it fails\n", howChecked(e.cfg, entry.Server))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fastest, "fastest", false, "pick the fastest server measured in about 10 seconds and switch automatically if it fails")
	cmd.Flags().BoolVar(&exhaustive, "exhaustive", false, "wait for all server tests with --fastest")
	cmd.Flags().StringVarP(&group, "group", "g", "", "only select from this subscription (or manual)")
	_ = cmd.RegisterFlagCompletionFunc("group", completeGroups)
	return cmd
}

func currentScanWinner(state *config.State, winner config.Entry) (config.Entry, error) {
	selection := selectionOf(winner)
	for _, entry := range state.Entries() {
		if selectionOf(entry) != selection {
			continue
		}
		// Selection resolves duplicate names to the first entry, as State.Current does.
		a, b := entry.Server, winner.Server
		if bytes.Equal(a.Outbound, b.Outbound) && reflect.DeepEqual(a.Chain, b.Chain) && reflect.DeepEqual(a.Pool, b.Pool) {
			return entry, nil
		}
		return config.Entry{}, fmt.Errorf("%s changed during the scan", clean(entry.String()))
	}
	return config.Entry{}, fmt.Errorf("%s was removed during the scan", clean(winner.String()))
}

// fastestFailFloor is how long a budgeted scan keeps waiting past its budget
// for the first usable sample before giving up: with the default 10s budget,
// about 20s in total. Unexported so tests can shrink it.
var fastestFailFloor = 10 * time.Second

// scanDisplay renders the budgeted scan's single refreshing stderr line, or
// plain lines when stderr is not a terminal (as pingWithProgress does).
type scanDisplay struct {
	out      io.Writer
	width    int
	total    int
	done     int
	best     engine.PingResult
	measured map[int]bool
	last     time.Time
}

// scanDrawInterval throttles redraws: measured speeds can arrive in bursts.
const scanDrawInterval = time.Second

func (d *scanDisplay) update(p engine.PingProgress, best engine.PingResult, measured bool) {
	if p.Phase == engine.PhaseLatency && p.EntryDone {
		d.done++
	}
	if measured {
		if d.measured == nil {
			d.measured = map[int]bool{}
		}
		d.measured[p.Result.Entry.Index] = true
	}
	d.best = best
	if d.out == nil || time.Since(d.last) < scanDrawInterval {
		return
	}
	d.draw()
}

func (d *scanDisplay) draw() {
	if d.out == nil {
		return
	}
	d.last = time.Now()
	line := fmt.Sprintf("%d/%d probed", d.done, d.total)
	if d.best.Entry.Server != nil {
		line += " · best: " + clean(d.best.Entry.Server.Name)
		if d.best.Speed > 0 {
			line += " " + speedText(d.best.Speed)
		}
	}
	if d.width == 0 {
		fmt.Fprintln(d.out, line)
		return
	}
	fmt.Fprintf(d.out, "\r\x1b[2K%s", line)
}

// finish parks the line: redraw the latest state, then end it.
func (d *scanDisplay) finish() {
	d.draw()
	if d.out != nil && d.width > 0 {
		fmt.Fprint(d.out, "\n")
	}
}

// partialNote says the budget cut the sample short of the whole group.
func (d *scanDisplay) partialNote(plan fastestPlan) {
	if d.out == nil || d.done >= len(plan.probe) {
		return
	}
	measured := len(d.measured) + len(plan.seed)
	fmt.Fprintf(d.out, "picked the best of %d measured; use --exhaustive to test all %d\n", measured, plan.total)
}

// scanFastest runs a budgeted or exhaustive fastest scan of plan.probe,
// seeded with the plan's fresh cached samples, and records what it measures
// in the ping cache. A budgeted scan reports progress on out, and gives up
// when nothing is measurable by budget + grace; an exhaustive one waits for
// every test as before.
func scanFastest(ctx context.Context, plan fastestPlan, opts engine.PingOptions, budget time.Duration, dir string, out io.Writer) (engine.PingResult, bool, error) {
	speedTest := opts.DownloadURL != ""
	if budget == 0 {
		results := engine.Ping(ctx, plan.probe, opts)
		saveScanCache(dir, results, speedTest, time.Now())
		best, ok := pickFastest(results)
		return best, ok, nil
	}

	// Ping drains active probes on cancellation. Some can still be setting
	// up or resolving addresses, so choose from progress without waiting for
	// that cleanup to finish.
	scanCtx, stop := context.WithCancel(ctx)
	defer stop()
	progress := opts.OnProgress
	updates := make(chan engine.PingProgress)
	opts.OnProgress = func(p engine.PingProgress) {
		select {
		case updates <- p:
		case <-scanCtx.Done():
		}
	}
	deadline := time.Now().Add(budget)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	budgetDone := timer.C
	// Full exhaustion can take minutes on a mostly dead subscription, so
	// bound the wait for the first usable sample.
	failTimer := time.NewTimer(budget + fastestFailFloor)
	defer failTimer.Stop()
	finished := make(chan []engine.PingResult, 1)
	go func() { finished <- engine.Ping(scanCtx, plan.probe, opts) }()

	samples := scanSamples{}
	disp := scanDisplay{out: out, total: len(plan.probe)}
	if out != nil && os.Getenv("TERM") != "dumb" {
		disp.width = pingTerminalWidth(out)
	}
	// Fresh cached samples compete with everything this run measures.
	best, _ := pickFastest(plan.seed)
	// Every return keeps what was measured for the next run.
	defer func() { savePingCache(dir, samples.records(speedTest)) }()
	for ctx.Err() == nil {
		if best.Entry.Server != nil && !time.Now().Before(deadline) {
			disp.finish()
			disp.partialNote(plan)
			return best, true, nil
		}
		select {
		case <-ctx.Done():
			disp.finish()
		case <-budgetDone:
			budgetDone = nil
		case <-failTimer.C:
			// The budget passed without a usable sample: stop waiting
			// instead of draining every dead server. Latency-only scans
			// still wait for exhaustion, as before.
			if best.Entry.Server == nil && speedTest {
				disp.finish()
				return engine.PingResult{}, false, fmt.Errorf(
					"no server measured a download speed within %s (%d of %d probed); use --exhaustive to keep waiting",
					(budget + fastestFailFloor).Round(time.Second), disp.done, len(plan.probe))
			}
		case results := <-finished:
			disp.finish()
			if best.Entry.Server != nil {
				return best, true, nil
			}
			best, ok := pickFastest(results)
			return best, ok, nil
		case p := <-updates:
			r := p.Result
			measured := p.Phase == engine.PhaseSpeed && r.SpeedErr == nil && r.Speed > 0
			if !speedTest {
				measured = p.Phase == engine.PhaseLatency && p.EntryDone
			}
			// Break ties by list order, since probes can finish in any order.
			if measured && r.Err == nil && (best.Entry.Server == nil || better(r, best) ||
				(r.Entry.Index < best.Entry.Index && !better(best, r))) {
				best = r
			}
			samples.add(p)
			disp.update(p, best, measured)
			if progress != nil {
				progress(p)
			}
		}
	}
	disp.finish()
	return engine.PingResult{}, false, nil
}

func pingCmd() *cobra.Command {
	var (
		group    string
		parallel int
		exit     bool
		quiet    bool
		speed    bool
	)
	cmd := &cobra.Command{
		Use:               "ping [server...]",
		Short:             "Measure latency through each server; --speed adds a download test; all by default",
		ValidArgsFunction: completeServers,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := load()
			if err != nil {
				return err
			}
			entries, err := e.state.GroupEntries(group)
			if err != nil {
				return err
			}
			if len(args) > 0 {
				entries = nil
			}
			for _, a := range args {
				en, err := e.state.FindInGroup(a, group)
				if err != nil {
					return err
				}
				entries = append(entries, en)
			}
			if len(entries) == 0 {
				return fmt.Errorf("no servers to test")
			}
			opts, note := e.pingOptions(parallel)
			if note != "" {
				fmt.Fprintln(os.Stderr, note)
			}
			// Happ-style by default: the connectivity check is one
			// request through each proxy; the speed test is its own
			// action, asked for with --speed.
			if !speed {
				opts.DownloadURL = ""
			}
			if exit {
				opts.ExitURL = "https://ipinfo.io/country"
			}
			var results []engine.PingResult
			if quiet {
				results = engine.Ping(cmd.Context(), entries, opts)
			} else {
				results = pingWithProgress(cmd.Context(), entries, opts, cmd.ErrOrStderr(), exit)
			}
			cur, hasCur := e.state.Current()
			current := 0
			if hasCur {
				current = cur.Index
			}
			return writePingResults(cmd.OutOrStdout(), results, current, exit)
		},
	}
	cmd.Flags().StringVarP(&group, "group", "g", "", "only test this subscription")
	cmd.Flags().IntVarP(&parallel, "parallel", "j", 16, "servers to test at once")
	cmd.Flags().BoolVar(&exit, "exit", false, "also show the country traffic really exits in (via ipinfo.io)")
	cmd.Flags().BoolVarP(&quiet, "quiet", "q", false, "only print the final sorted results")
	cmd.Flags().BoolVar(&speed, "speed", false, "also measure download speed (the default is the latency request only)")
	_ = cmd.RegisterFlagCompletionFunc("group", completeGroups)
	return cmd
}

// pingOptions sets up testing servers, plus a note on how they're reached.
// They're tested directly, never through proxy-router's own TUN, which
// would measure the server it uses too: the TUN service hands out sockets
// that leave around it (see tun.ServeOutside).
func (e *env) pingOptions(parallel int) (engine.PingOptions, string) {
	o := engine.PingOptions{
		URL:              e.cfg.Ping.URL,
		Timeout:          e.cfg.Ping.Timeout.D(),
		Parallel:         parallel,
		PerEndpoint:      e.cfg.Ping.PerEndpoint,
		DownloadParallel: e.cfg.Ping.DownloadParallel,
		DownloadURL:      e.cfg.Ping.DownloadURL,
		Config:           e.cfg,
	}
	if own := e.ownTUN(); own != "" {
		if runtime.GOOS == "windows" {
			iface, err := netif.Physical(own)
			if err != nil {
				o.Resolve = e.resolverIf("")
				return o, fmt.Sprintf("Cannot find an uplink outside %s: %v", own, err)
			}
			o.Interface, o.Resolve = iface, e.resolver(iface, 0)
			return o, fmt.Sprintf("Testing servers via %s outside %s", iface, own)
		}
		path := outsidePath()
		err := tun.CheckOutside(path)
		if err == nil {
			err = engine.ControlSockets(tun.OutsideControl(path))
		}
		if err != nil {
			o.Resolve = e.resolverIf("")
			return o, fmt.Sprintf("TUN mode is on (%s), but its service can't let ping around it (%v); "+
				"servers are tested through it, and so through the server it uses", own, err)
		}
		// Server names are looked up around the TUN too (DoH dials through
		// Xray's dialer).
		o.Resolve = e.resolver("", 0)
		return o, fmt.Sprintf("TUN mode is on (%s); testing servers around it", own)
	}
	iface, note := e.outboundInterface()
	o.Interface, o.Resolve = iface, e.resolverIf(iface)
	return o, note
}

// scanAgo names how old a cached scan is, for the reuse note.
func scanAgo(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h ago", int(d.Hours()))
}

// pickFastest picks the best working result: the fastest download, else (no
// download measured) the lowest latency. A server whose download stalled is
// still a candidate: it answered the latency probe, so it may carry real
// traffic; it just ranks below servers with a measured speed. A pool only if
// no single server works: its health check is a short request, which can't
// see a member that connects and then stalls, so it may keep using one.
func pickFastest(results []engine.PingResult) (engine.PingResult, bool) {
	best, found := engine.PingResult{}, false
	for _, r := range results {
		if r.Err == nil && (!found || better(r, best)) {
			best, found = r, true
		}
	}
	return best, found
}

// better reports whether a should be picked over b (both working).
func better(a, b engine.PingResult) bool {
	if ap, bp := a.Entry.Server.Pool != nil, b.Entry.Server.Pool != nil; ap != bp {
		return bp
	}
	if (a.Speed > 0) != (b.Speed > 0) {
		return a.Speed > 0
	}
	if a.Speed > 0 && a.Speed != b.Speed {
		return a.Speed > b.Speed
	}
	if (a.SpeedErr == nil) != (b.SpeedErr == nil) {
		return a.SpeedErr == nil
	}
	return a.Latency < b.Latency
}

// pingSummary is "4.2 Mbit/s, 120ms", "stalled, 120ms", or just the latency.
func pingSummary(r engine.PingResult) string {
	lat := r.Latency.Round(time.Millisecond).String()
	switch {
	case r.Speed > 0:
		return speedText(r.Speed) + ", " + lat
	case r.SpeedErr != nil:
		return speedFailure(r.SpeedErr) + ", " + lat
	}
	return lat
}

// speedFailure says why a reachable server has no speed. "speed:" keeps a
// failed speed test from reading like the server itself timed out.
func speedFailure(err error) string {
	switch {
	case errors.Is(err, engine.ErrStalled):
		return "stalled"
	case errors.Is(err, engine.ErrTooSlow):
		return "too slow"
	}
	return "speed: " + shortErr(err)
}

// speedText formats bytes per second as megabits, like speed tests do.
func speedText(bps float64) string {
	mbit := bps * 8 / 1e6
	if mbit < 10 {
		return fmt.Sprintf("%.1f Mbit/s", mbit)
	}
	return fmt.Sprintf("%.0f Mbit/s", mbit)
}

func (e *env) resolverIf(iface string) engine.Resolver {
	if iface == "" && !e.cfg.ResolveLocally {
		return nil
	}
	return e.resolver(iface, 0)
}

func shortErr(err error) string {
	s := clean(err.Error())
	if strings.Contains(s, "Client.Timeout") || strings.Contains(s, "deadline exceeded") {
		return "timeout"
	}
	if i := strings.LastIndex(s, ": "); i >= 0 && len(s) > 80 {
		s = s[i+2:]
	}
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

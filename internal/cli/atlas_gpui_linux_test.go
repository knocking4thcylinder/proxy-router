//go:build linux && cgo

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/knocking4thcylinder/proxy-router/internal/config"
	"github.com/knocking4thcylinder/proxy-router/internal/service"
	"github.com/knocking4thcylinder/proxy-router/internal/share"
)

func TestGPUIBridge(t *testing.T) {
	p := gpuiTestPanel(t)
	requests := make(chan []byte, 1)
	requests <- []byte(`{"Action":"default","Direct":true}`)
	close(requests)
	var output bytes.Buffer
	if err := p.serveGPUI(&output, requests, nil); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&output)
	var before, after atlasState
	var reply map[string]string
	for _, dest := range []any{&before, &reply, &after} {
		if err := dec.Decode(dest); err != nil {
			t.Fatal(err)
		}
	}
	if before.Default != "proxy" || reply["Command"] != "done" || reply["Error"] != "" || after.Default != "direct" {
		t.Fatalf("default changed from %q to %q with reply %v", before.Default, after.Default, reply)
	}
}

func TestGPUIQuitTray(t *testing.T) {
	p := gpuiTestPanel(t)
	quit := testTrayQuit(t, p.t.dir)
	requests := make(chan []byte, 1)
	requests <- []byte(`{"Action":"quitTray"}`)
	close(requests)
	var out bytes.Buffer
	if err := p.serveGPUI(&out, requests, nil); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	var state atlasState
	var reply struct{ Action, Command, Error string }
	if err := dec.Decode(&state); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&reply); err != nil || reply.Action != "quitTray" || reply.Command != "done" || reply.Error != "" {
		t.Fatalf("quit reply: %+v, %v", reply, err)
	}
	expectTrayQuit(t, quit)
}

func TestGPUIRejectsUnsupportedActions(t *testing.T) {
	p := gpuiTestPanel(t)
	requests := make(chan []byte, 1)
	requests <- []byte(`{"Action":"unsupported"}`)
	close(requests)
	if err := p.serveGPUI(&bytes.Buffer{}, requests, nil); err == nil {
		t.Fatal("accepted unknown action")
	}
}

func gpuiTestPanel(t *testing.T) *panel {
	dir := t.TempDir()
	target := service.Target{Scope: service.User, User: &user.User{HomeDir: dir}}
	return &panel{t: &tray{dir: dir, userT: target, sysT: target}}
}

func TestGPUIAddRule(t *testing.T) {
	p := gpuiTestPanel(t)
	state, err := p.atlasState()
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(atlasRequest{Action: "save", Revision: state.Revision, Kind: "Services", Value: "example.org", Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan []byte, 2)
	requests <- request
	requests <- request
	close(requests)
	var out bytes.Buffer
	if err = p.serveGPUI(&out, requests, nil); err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(&out)
	var before, after atlasState
	var ok, stale map[string]string
	for _, dest := range []any{&before, &ok, &after, &stale} {
		if err := d.Decode(dest); err != nil {
			t.Fatal(err)
		}
	}
	if ok["Error"] != "" || len(after.Rules) != 1 || !after.Rules[0].Direct || stale["Error"] == "" {
		t.Fatalf("save %v, rules %v, stale %v", ok, after.Rules, stale)
	}
}

func TestGPUIEditAndGroupLifecycle(t *testing.T) {
	p := gpuiTestPanel(t)
	run := func(q atlasRequest) (atlasState, json.RawMessage) {
		t.Helper()
		state, err := p.atlasState()
		if err != nil {
			t.Fatal(err)
		}
		q.Revision = state.Revision
		data, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		in := make(chan []byte, 1)
		in <- data
		close(in)
		var buf bytes.Buffer
		if err = p.serveGPUI(&buf, in, nil); err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(&buf)
		var initial atlasState
		var reply struct {
			Command, Action, Error string
			Result                 json.RawMessage
		}
		if err = dec.Decode(&initial); err != nil {
			t.Fatal(err)
		}
		if err = dec.Decode(&reply); err != nil {
			t.Fatal(err)
		}
		if reply.Error != "" || reply.Action != q.Action || reply.Command != "done" {
			t.Fatalf("%s: %+v", q.Action, reply)
		}
		after, err := p.atlasState()
		if err != nil {
			t.Fatal(err)
		}
		return after, reply.Result
	}
	_, catalog := run(atlasRequest{Action: "catalog"})
	var services map[string][]string
	if err := json.Unmarshal(catalog, &services); err != nil || len(services) == 0 {
		t.Fatal("missing services", err)
	}
	for _, item := range []struct{ kind, value string }{{"Services", "example.org"}, {"IP", "203.0.113.1"}, {"Apps", "firefox"}, {"CLI", "/usr/bin/curl"}} {
		_, result := run(atlasRequest{Action: "validate", Kind: item.kind, Value: item.value})
		var rule atlasRule
		if err := json.Unmarshal(result, &rule); err != nil || rule.Key == "" {
			t.Fatalf("%s validation: %s", item.kind, result)
		}
	}
	state, _ := run(atlasRequest{Action: "save", Kind: "Services", Value: "example.org", Direct: true})
	first := state.Rules[0]
	state, _ = run(atlasRequest{Action: "save", Key: first.Key, Kind: "IP", Value: "203.0.113.1", Direct: true, RuleLabel: RuleLabel{Alias: "Test", Section: "Work"}})
	if len(state.Rules) != 1 || state.Rules[0].Key == first.Key || state.Rules[0].Alias != "Test" {
		t.Fatal(state.Rules)
	}
	key := state.Rules[0].Key
	state, _ = run(atlasRequest{Action: "section", PreviousSection: "Work", RuleLabel: RuleLabel{Section: "Other"}})
	if state.Rules[0].Section != "Other" {
		t.Fatal(state.Rules)
	}
	run(atlasRequest{Action: "sectionTarget", PreviousSection: "Other", Direct: true})
	state, _ = run(atlasRequest{Action: "section", PreviousSection: "Other"})
	if state.Rules[0].Section != "" || !state.Rules[0].Direct {
		t.Fatal(state.Rules)
	}
	state, _ = run(atlasRequest{Action: "delete", Key: key})
	if len(state.Rules) != 0 {
		t.Fatal(state.Rules)
	}
}

func TestGPUISettings(t *testing.T) {
	p := gpuiTestPanel(t)
	state, err := config.LoadState(p.t.dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}}
	state.SelectAuto(state.Entries()[0], config.ManualGroup)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	before, err := p.atlasState()
	if err != nil {
		t.Fatal(err)
	}
	if before.Connected || !before.Auto {
		t.Fatalf("unexpected initial settings, connected=%v auto=%v", before.Connected, before.Auto)
	}
	in := make(chan []byte, 2)
	in <- []byte(`{"Action":"auto","Enabled":false}`)
	data, err := json.Marshal(atlasRequest{Action: "mode", Enabled: !before.Tun})
	if err != nil {
		t.Fatal(err)
	}
	in <- data
	close(in)
	var out bytes.Buffer
	if err := p.serveGPUI(&out, in, nil); err != nil {
		t.Fatal(err)
	}
	reopened := &panel{t: &tray{dir: p.t.dir, userT: p.t.userT, sysT: p.t.sysT}}
	after, err := reopened.atlasState()
	if err != nil {
		t.Fatal(err)
	}
	if after.Auto || after.Tun == before.Tun || after.Connected || after.Current != before.Current {
		t.Fatalf("unexpected settings response %s", out.String())
	}
}

func TestGPUIRoutingErrorRecovery(t *testing.T) {
	p := gpuiTestPanel(t)
	if _, err := p.atlasState(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.t.dir, "routing.yaml")
	for _, test := range []struct {
		yaml, route string
		problem     bool
	}{
		{"default: [", "", true},
		{"default: direct", "direct", false},
	} {
		if err := os.WriteFile(path, []byte(test.yaml), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := p.atlasState()
		if err != nil || s.Default != test.route || (s.Problem != "") != test.problem {
			t.Fatalf("route=%q problem=%q err=%v", s.Default, s.Problem, err)
		}
	}
}

func TestGPUIStartup(t *testing.T) {
	for _, response := range []string{"", `{"Action":"power"}`, `{"Action":"ready"}`, `{"Action":"ready","Acknowledges":true}`, `{"Action":"x11"}`} {
		cmd := exec.Command("sh", "-c", `read -r initial && test "$initial" = '{}' && echo "$1"`, "panel", response)
		input, _, acks, err := startGPUI(cmd, []byte("{}"))
		if err == nil {
			input.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		}
		if (err == nil) != (response == `{"Action":"ready"}` || response == `{"Action":"ready","Acknowledges":true}`) ||
			acks != (response == `{"Action":"ready","Acknowledges":true}`) ||
			(err == errNeedsX11) != (response == `{"Action":"x11"}`) {
			t.Fatalf("startup with %q: %v", response, err)
		}
	}
}

func TestGPUIFastestDefault(t *testing.T) {
	p := gpuiTestPanel(t)
	if _, err := p.atlasState(); err != nil {
		t.Fatal(err)
	}
	if err := setAtlasDefault(p.t.dir, "direct"); err != nil {
		t.Fatal(err)
	}
	p.t.exe = "/bin/false"
	if _, err := p.atlasAction(atlasRequest{Action: "fastest"}); err == nil {
		t.Fatal("expected scan failure")
	}
	if s, _ := p.atlasState(); s.Default != "direct" {
		t.Fatal("failed scan changed default")
	}
	state, err := config.LoadState(p.t.dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Manual = []*share.Server{{Name: "Paris"}}
	state.SelectAuto(state.Entries()[0], config.ManualGroup)
	if err := state.Save(); err != nil {
		t.Fatal(err)
	}
	p.t.exe = "/bin/true"
	if _, err := p.atlasAction(atlasRequest{Action: "fastest"}); err != nil {
		t.Fatal(err)
	}
	if s, _ := p.atlasState(); s.Default != "proxy" || s.Servers[0].Recent != 0 {
		t.Fatal("scan did not activate and remember proxy")
	}
}

func TestGPUISubscriptionActions(t *testing.T) {
	p := gpuiTestPanel(t)
	st, err := config.LoadState(p.t.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Subscriptions = []*config.Subscription{{Name: "Example", URL: "https://example.invalid/private-token", LastError: "private-token"}}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	in := make(chan []byte, 4)
	in <- []byte(`{"Action":"subAdd","Value":"http://example.invalid/private-token"}`)
	in <- []byte(`{"Action":"subRemove","Name":"Example"}`)
	in <- []byte(`{"Action":"subUpdate","Name":"Example"}`)
	in <- []byte(`{"Action":"subUpdateAll"}`)
	close(in)
	var out bytes.Buffer
	if err := p.serveGPUI(&out, in, nil); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out.Bytes(), []byte("private-token")) {
		t.Fatal("subscription token leaked to GPUI")
	}
	d := json.NewDecoder(&out)
	var replies []string
	var last atlasState
	for d.More() {
		var msg struct {
			atlasState
			Command, Action, Error string
		}
		if err := d.Decode(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Command == "done" {
			if (msg.Action == "subRemove") != (msg.Error == "") {
				t.Fatalf("unexpected %s error %q", msg.Action, msg.Error)
			}
			replies = append(replies, msg.Action)
		} else {
			last = msg.atlasState
		}
	}
	if len(replies) != 4 || last.Subscriptions == nil || len(last.Subscriptions) != 0 || last.Busy {
		t.Fatalf("unexpected replies %v or state %+v", replies, last)
	}
}

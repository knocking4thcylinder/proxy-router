//go:build linux && cgo

package cli

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"os/user"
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
	if err := p.serveGPUI(&output, nil, requests, nil); err != nil {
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

func TestGPUIRejectsUnsupportedActions(t *testing.T) {
	p := gpuiTestPanel(t)
	requests := make(chan []byte, 1)
	requests <- []byte(`{"Action":"unsupported"}`)
	close(requests)
	if err := p.serveGPUI(&bytes.Buffer{}, nil, requests, nil); err == nil {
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
	if err = p.serveGPUI(&out, nil, requests, nil); err != nil {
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
		if err = p.serveGPUI(&buf, nil, in, nil); err != nil {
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
	if err := p.serveGPUI(&out, nil, in, nil); err != nil {
		t.Fatal(err)
	}
	after, err := p.atlasState()
	if err != nil {
		t.Fatal(err)
	}
	if after.Auto || after.Tun == before.Tun || after.Connected || after.Current != before.Current {
		t.Fatalf("unexpected settings response %s", out.String())
	}
}

func TestGPUIStartup(t *testing.T) {
	for _, response := range []string{"", `{"Action":"power"}`, `{"Action":"ready"}`} {
		cmd := exec.Command("sh", "-c", `read -r initial && test "$initial" = '{}' && echo "$1"`, "panel", response)
		input, _, err := startGPUI(cmd, []byte("{}"))
		if err == nil {
			input.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		}
		if (err == nil) != (response == `{"Action":"ready"}`) {
			t.Fatalf("startup with %q: %v", response, err)
		}
	}
}

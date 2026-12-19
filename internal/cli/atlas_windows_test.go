package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestAtlasWindowsBridge(t *testing.T) {
	p := &panel{dir: t.TempDir()}
	var out bytes.Buffer
	input := "{bad}\n" + `{"Action":"validate","Kind":"CLI","Value":"C:\\Tools\\curl.exe"}` + "\n" + `{"Action":"state"}` + "\n"
	if err := p.serve(strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 3 || !bytes.Contains(lines[0], []byte(`"Error"`)) {
		t.Fatalf("unexpected replies: %s", out.String())
	}
	var command atlasRule
	if err := json.Unmarshal(lines[1], &command); err != nil || command.Kind != "CLI" || command.Title != "curl.exe" {
		t.Fatalf("command: %s", lines[1])
	}
	var state atlasState
	if err := json.Unmarshal(lines[2], &state); err != nil || state.Problem != "" || state.Revision == "" || state.Servers == nil || state.Rules == nil {
		t.Fatalf("state: %s", lines[2])
	}
	save := atlasRequest{Action: "save", Kind: "Apps", Value: "example.exe", Direct: true, Revision: state.Revision, RuleLabel: RuleLabel{Alias: "例", Section: "Work"}}
	if _, err := p.atlasAction(save); err != nil {
		t.Fatal(err)
	}
	next, err := p.snapshot()
	if err != nil || len(next.Rules) != 1 || next.Rules[0].Alias != "例" || !next.Rules[0].Direct || next.Revision == state.Revision {
		t.Fatalf("saved state: %+v, %v", next, err)
	}
	if _, err = p.atlasAction(save); err == nil {
		t.Fatal("accepted a stale revision")
	}
}

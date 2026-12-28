package managed

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"testing"
)

func TestManagedSettings(t *testing.T) {
	for _, body := range []string{"", "null", "[]", "true", "{}{}", "{}x", `{"version":2}`, `{"version":null}`,
		`{"version":"1"}`, `{"version":1.0}`, `{"Version":1}`, `{"unknown":true}`, `{"mcp":false,"mcp":true}`,
		`{"mcp":false,"\u006dcp":false}`, `{"pairing":1}`, `{"markdown":null}`, `{"mcp":"false"}`, `{"screenshots":[]}`,
		`{"connectors":null}`, `{"connectors":"notes"}`, `{"connectors":[null]}`, `{"connectors":[1]}`, `{"connectors":[""]}`} {
		p := parse([]byte(body))
		if p.Status != "invalid" || p.Reason == "" || p.Allows("notes") || p.Allows("ics") || p.Pairing || p.Markdown || p.MCP || p.Screenshots {
			t.Errorf("%s left access open or gave no reason: %+v", body, p)
		}
	}
	all := parse([]byte("{}\n"))
	if all.Status != "valid" || !all.Allows("notes") || !all.Allows("ics") || !all.Allows("highlights") || !all.Pairing || !all.Markdown || !all.MCP || !all.Screenshots {
		t.Fatalf("defaults: %+v", all)
	}
	p := parse([]byte(`{"version":1,"connectors":["notes","ics"],"markdown":false,"pairing":false,"screenshots":false}`))
	if p.Status != "valid" || p.Allows("notes") || p.Allows("reminders") || !p.Allows("ics") || p.Pairing || !p.MCP || p.Screenshots {
		t.Fatalf("mixed rules: %+v", p)
	}
	if p = parse([]byte(`{"connectors":[]}`)); p.Status != "valid" || p.Allows("notes") || p.Allows("ics") || p.Allows("highlights") {
		t.Fatalf("empty allow list: %+v", p)
	}
}

func TestManagedGuide(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/MANAGED.md")
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, row := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\|").FindAllSubmatch(doc, -1) {
		got = append(got, string(row[1]))
	}
	var settings Settings
	for name := range settings.fields() {
		want = append(want, name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("guide keys %q, parser keys %q", got, want)
	}
	example := regexp.MustCompile("(?s)```json\\n(.*?)\\n```").FindSubmatch(doc)
	if len(example) != 2 || parse(example[1]).Status != "valid" {
		t.Fatal("the example must load as managed settings")
	}
}

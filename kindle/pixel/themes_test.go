package main

import "testing"

func TestDeskThemes(t *testing.T) {
	f := open(t, nil)
	for _, name := range []string{"shelf", "type", "blueprint", "botanical", "month"} {
		f.ok("theme", name)
		f.check(map[string]any{"theme": name})
		f.ok("theme", "pixel")
		r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desk_look","arguments":{"setting":"theme","value":"`+name+`"}}}`)
		if result, ok := r[1]["result"].(map[string]any); !ok || result["isError"] == true {
			t.Fatal(r[1])
		}
		f.check(map[string]any{"theme": name})
	}
	f.fails(exitUsage, "theme", "unknown")
}

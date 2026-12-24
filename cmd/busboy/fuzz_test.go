package main

import "testing"

// FuzzMCPFrame: the MCP line guard never panics, whatever a client sends.
func FuzzMCPFrame(f *testing.F) {
	for _, s := range []string{"", "[]", "{}", "not json", "[1]", "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}", "[{\"jsonrpc\":\"2.0\",\"id\":{},\"method\":\"x\"}]"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		code, _ := mcpFrameError(b)
		if code != 0 && code != -32700 && code != -32600 {
			t.Fatalf("code %d", code)
		}
	})
}

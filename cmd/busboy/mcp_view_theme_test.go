package main

import (
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/assets/brand"
)

// 0.7.1: the MCP Apps view carries the shared busboy.sh stylesheet and stays
// offline. Its script tag really closes (it used to end in an escaped close
// tag, so a browser never ran it), and it no longer shadows window.history,
// which broke clicking into a folder.
func TestMCPViewTheme(t *testing.T) {
	v := mcpViewPage
	if strings.Contains(v, "__BUSBOY_THEME__") || !strings.Contains(v, brand.Theme) {
		t.Fatal("shared theme not inlined in the MCP view")
	}
	if !strings.Contains(v, "</script></body>") || strings.Contains(v, `<\/script>`) {
		t.Fatal("MCP view script tag is not closed")
	}
	if strings.Contains(v, "history.push") || strings.Contains(v, "history=[]") {
		t.Fatal("MCP view shadows window.history")
	}
	low := strings.ToLower(v)
	for _, bad := range []string{"http:", "https:", "url(", "@import", "<link"} {
		if strings.Contains(low, bad) {
			t.Errorf("MCP view must stay offline, found %q", bad)
		}
	}
	// 0.7.2: no fake window chrome; category and verdict colours; still read-only
	for _, want := range []string{"panel(", "ui/initialize", "--ink:#111111", "var(--c-", "var(--g-", "var(--v-rm)"} {
		if !strings.Contains(v, want) {
			t.Errorf("MCP view missing %q", want)
		}
	}
	for _, bad := range []string{"bb-win", "bb-bar", "fetch(", "api/rm", "Move to holding", "__BUSBOY_LIVE__"} {
		if strings.Contains(v, bad) {
			t.Errorf("MCP view must stay read-only and chrome-free, found %q", bad)
		}
	}
}

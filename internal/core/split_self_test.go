package core

import (
	"strings"
	"testing"
)

// busboy, its lsof child and same-folder parents aren't "running processes".
func TestSplitSelf(t *testing.T) {
	procs := ParseLsof("p100\ncbusboy\nR90\nn/w/a\np101\nclsof\nR100\nn/w/a\np90\nctime\nR80\nn/w/a\np80\nczsh\nR70\nn/w/a\np70\ncTerminal\nR1\nn/\np200\ncnode\nR70\nn/w/a\n")
	if procs[0].PPID != 90 {
		t.Fatalf("ppid not parsed: %+v", procs[0])
	}
	got := SplitSelf(procs, 100, 90, "/w/a")
	var names []string
	for _, p := range got {
		names = append(names, p.Cmd)
	}
	if strings.Join(names, ",") != "Terminal,node" {
		t.Fatalf("left %v; want Terminal,node (a real node in the folder must stay)", names)
	}
}

package core

import "testing"

func TestDecideDenyByDefault(t *testing.T) {
	r := Rule{ProofSets: [][]string{{ReachableFromRemote, CleanTree}}}
	if Decide(r, nil) != Keep {
		t.Fatal("no evidence must be keep")
	}
	if Decide(r, []Reason{NewReason(ReachableFromRemote, Proof, nil)}) != Keep {
		t.Fatal("partial proof must be keep")
	}
	full := []Reason{NewReason(ReachableFromRemote, Proof, nil), NewReason(CleanTree, Proof, nil)}
	if Decide(r, full) != Removable {
		t.Fatal("full proof")
	}
	if Decide(r, append(full, NewReason(StashMatch, Warn, nil))) != Review {
		t.Fatal("warn -> review")
	}
	if Decide(r, append(full, NewReason(LiveSession, Block, nil))) != Keep {
		t.Fatal("block -> keep")
	}
	if Decide(r, append(full, NewReason(AgentStateHint, Info, nil))) != Removable {
		t.Fatal("info must not change verdict")
	}
}

func TestMostConservative(t *testing.T) {
	if MostConservative(Removable, Keep) != Keep || MostConservative(Review, ReportOnly) != ReportOnly || MostConservative(Removable) != Removable {
		t.Fatal("rank")
	}
}

func TestParseLsof(t *testing.T) {
	ps := ParseLsof("p12\ncCodex Helper\nfcwd\nn/Users/x/.codex/worktrees/x\np13\nczsh\nfcwd\nn/\n")
	if len(ps) != 2 || ps[0].Cmd != "Codex Helper" || ps[0].Cwd != "/Users/x/.codex/worktrees/x" {
		t.Fatalf("%+v", ps)
	}
	if len(ProcsUnder(ps, "/Users/x/.codex/worktrees/x")) != 1 {
		t.Fatal("under")
	}
}

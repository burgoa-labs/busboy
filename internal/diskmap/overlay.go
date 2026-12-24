package diskmap

import (
	"path/filepath"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
)

// PinsFor returns scan item paths that live under root.
func PinsFor(root string, items []core.Item) []string {
	var pins []string
	for _, it := range items {
		if under(root, it.Path) {
			pins = append(pins, it.Path)
		}
	}
	return pins
}

func under(root, p string) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	return p != root && (root == "/" || strings.HasPrefix(p, root+string(filepath.Separator)))
}

// Overlay copies scan verdicts, labels and reason codes onto the matching
// nodes and totals their scan sizes for top-level live items. Reason messages must already be
// localized (output.Localize). It returns how many nodes were annotated.
func Overlay(m *Map, items []core.Item) int {
	const staleRegistration = "stale_registration"
	skipStaleAt := make(map[string]bool)
	for _, it := range items {
		if it.Kind != staleRegistration {
			skipStaleAt[filepath.Clean(it.Path)] = true
		}
	}

	n := 0
	m.Overlay = true
	m.Summary = Summary{}
	for _, it := range items {
		path := filepath.Clean(it.Path)
		stale := it.Kind == staleRegistration
		if (stale && skipStaleAt[path]) || !core.Within(path, filepath.Clean(m.Root)) {
			continue
		}
		node := m.Find(path)
		if node == nil || node.Path != path {
			continue
		}
		node.Verdict, node.HeldBack = NodeVerdict(it)
		node.Category = it.Category
		node.Label = it.Label
		node.Reasons = node.Reasons[:0]
		if node.HeldBack != "" {
			node.Reasons = append(node.Reasons, heldBackReason(node.HeldBack))
		}
		for _, r := range it.Reasons {
			if r.Severity == core.Info {
				continue
			}
			node.Reasons = append(node.Reasons, NodeReason{Code: r.Code, Severity: string(r.Severity), Message: r.Message})
		}
		n++
		if stale {
			skipStaleAt[path] = true
			continue
		}
		if it.NestedIn != "" {
			continue
		}
		s := &m.Summary
		switch {
		case node.HeldBack != "":
			s.HeldBack++
			s.HeldBackBytes += it.SizeBytes
		case it.Verdict == core.Removable:
			s.Removable++
			s.RemovableBytes += it.SizeBytes
		case it.Verdict == core.Review:
			s.Review++
			s.ReviewBytes += it.SizeBytes
		case it.Verdict == core.ReportOnly:
			s.ReportOnly++
			s.ReportOnlyBytes += it.SizeBytes
		case it.Verdict == core.Keep:
			s.Keep++
			s.KeepBytes += it.SizeBytes
		}
	}
	return n
}

// HeldBackCode is the reason code a map node gets when a protection holds
// back an item whose verdict is removable.
const HeldBackCode = "HELD_BACK"

// NodeVerdict is the verdict a map node shows for a scan item. A removable
// item a protection holds back is shown as kept (never green, never
// selectable to move), with why it is held back.
func NodeVerdict(it core.Item) (verdict, heldBack string) {
	if it.Verdict == core.Removable && it.HeldBack != "" {
		return string(core.Keep), it.HeldBack
	}
	return string(it.Verdict), ""
}

func heldBackReason(why string) NodeReason {
	return NodeReason{Code: HeldBackCode, Severity: string(core.Block), Message: "Held back as protected: " + strings.TrimPrefix(why, "protected: ")}
}

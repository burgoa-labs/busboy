package diskmap

import (
	"fmt"
	"sort"
)

// LevelTiles is the one-level-at-a-time view shared by the terminal treemap
// (and mirrored line for line by levelTiles in template.html): the direct
// children of a folder, biggest first, at most max tiles.
//
//   - A roll-up ("N smaller items" from the walk) is opened up: the items it
//     still lists by name become ordinary tiles, and whatever it no longer
//     lists becomes one "N tiny items" tile, which cannot be opened.
//   - If more than max tiles remain, the smallest fold into one tile that can
//     be opened. At the top it is "Other · N items"; inside an opened fold it
//     is "More · N items", so opening Other never shows the same tile again.
func LevelTiles(children []*Node, max int, inFold bool) []*Node {
	if max <= 1 {
		max = 12
	}
	var real []*Node
	var tinySize int64
	tinyCount := 0
	for _, c := range children {
		if c == nil || c.Size <= 0 {
			continue
		}
		switch c.Kind {
		case "other":
			var listed int64
			n := 0
			for _, k := range c.Children {
				if k.Size > 0 {
					real = append(real, k)
					listed += k.Size
					n++
				}
			}
			if rs, rc := c.Size-listed, c.Count-n; rs > 0 {
				tinySize += rs
				if rc < 1 {
					rc = 1
				}
				tinyCount += rc
			}
		case "tiny":
			tinySize += c.Size
			tinyCount += c.Count
		default:
			real = append(real, c)
		}
	}
	sort.SliceStable(real, func(i, j int) bool { return real[i].Size > real[j].Size })
	var tiny *Node
	if tinySize > 0 {
		tiny = &Node{Kind: "tiny", Size: tinySize, Count: tinyCount, Name: plural(tinyCount, "tiny item")}
	}
	extra := 0
	if tiny != nil {
		extra = 1
	}
	if len(real)+extra <= max {
		out := append([]*Node{}, real...)
		if tiny != nil {
			out = append(out, tiny)
		}
		return out
	}
	head := append([]*Node{}, real[:max-1]...)
	rest := append([]*Node{}, real[max-1:]...)
	fold := &Node{Kind: "fold", Count: len(rest)}
	for _, c := range rest {
		fold.Size += c.Size
	}
	if tiny != nil {
		rest = append(rest, tiny)
		fold.Size += tiny.Size
		fold.Count += tiny.Count
	}
	fold.Children = rest
	word := "Other"
	if inFold {
		word = "More"
	}
	fold.Name = fmt.Sprintf("%s · %s", word, plural(fold.Count, "item"))
	fold.Label = word // breadcrumb text
	return append(head, fold)
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}

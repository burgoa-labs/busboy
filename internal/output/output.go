// Package output renders a scan report as a human table or JSON.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/burgoa-labs/busboy/internal/core"
	"github.com/burgoa-labs/busboy/internal/i18n"
	"github.com/burgoa-labs/busboy/internal/scan"
)

// Localize fills every reason's Message in lang.
func Localize(rep *scan.Report, lang string) {
	for i := range rep.Items {
		for j := range rep.Items[i].Reasons {
			r := &rep.Items[i].Reasons[j]
			r.Message = i18n.Reason(lang, r.Code, r.Args)
		}
	}
}

// JSON writes the report as indented JSON.
func JSON(w io.Writer, rep *scan.Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}

// Human writes a compact table, biggest first within each verdict.
func Human(w io.Writer, rep *scan.Report, lang string) {
	home, _ := os.UserHomeDir()
	fmt.Fprintln(w, i18n.T(lang, "ui.header", map[string]string{"count": strconv.Itoa(rep.Totals.Items), "size": i18n.Size(lang, rep.Totals.Bytes)}))
	fmt.Fprintln(w)
	items := append([]core.Item{}, rep.Items...)
	order := map[core.Verdict]int{core.Removable: 0, core.Review: 1, core.ReportOnly: 2, core.Keep: 3}
	sort.SliceStable(items, func(i, j int) bool {
		if order[items[i].Verdict] != order[items[j].Verdict] {
			return order[items[i].Verdict] < order[items[j].Verdict]
		}
		return items[i].SizeBytes > items[j].SizeBytes
	})
	fmt.Fprintf(w, "%-12s %10s  %-56s %s\n", i18n.T(lang, "ui.col.verdict", nil), i18n.T(lang, "ui.col.size", nil), i18n.T(lang, "ui.col.path", nil), i18n.T(lang, "ui.col.why", nil))
	for _, it := range items {
		if it.NestedIn != "" {
			continue
		}
		p := it.Path
		if home != "" && strings.HasPrefix(p, home+"/") {
			p = "~" + p[len(home):]
		}
		if it.Label != "" {
			p += " [" + it.Label + "]"
		}
		why := why(it)
		size := i18n.Size(lang, it.SizeBytes)
		if !it.SizeComplete {
			size = "≥" + size
		}
		fmt.Fprintf(w, "%-12s %10s  %-56s %s\n", i18n.T(lang, "verdict."+string(it.Verdict), nil), size, p, why)
	}
	fmt.Fprintln(w)
	for _, v := range []core.Verdict{core.Removable, core.Review, core.ReportOnly, core.Keep} {
		if n := rep.Totals.ByVerdict[string(v)]; n > 0 {
			fmt.Fprintln(w, i18n.T(lang, "ui.totals", map[string]string{"verdict": i18n.T(lang, "verdict."+string(v), nil), "count": strconv.Itoa(n), "size": i18n.Size(lang, rep.Totals.BytesByVerdict[string(v)])}))
		}
	}
	if rep.Incomplete {
		fmt.Fprintln(w, i18n.T(lang, "ui.incomplete", nil))
	}
	fmt.Fprintln(w, i18n.T(lang, "ui.readonly", nil))
}

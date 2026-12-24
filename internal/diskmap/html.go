package diskmap

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"

	"github.com/burgoa-labs/busboy/assets/brand"
)

//go:embed template.html
var template string

const marker = "__BUSBOY_DATA__"

// inlineSVG drops the xmlns attribute (not needed inside HTML) so the page
// carries no URL at all, and sizes the mark for the header.
func inlineSVG(s, class string) string {
	s = strings.Replace(s, ` xmlns="http://www.w3.org/2000/svg"`, "", 1)
	s = strings.Replace(s, ` width="1024" height="1024"`, ` class="`+class+`" aria-hidden="true"`, 1)
	return strings.TrimSpace(s)
}

// RenderHTML writes one self-contained HTML file: inline CSS, inline JS, the
// inline Busboy mark (favicon as a base64 data: URI) and the tree as JSON.
// No external URLs, so it works fully offline.
func RenderHTML(w io.Writer, m *Map) error { return render(w, m, nil) }

// RenderLiveHTML is the page busboy map serves on 127.0.0.1: the same page
// plus the live session (API path and token) that turns on "Move to holding".
// Static pages never get it: their live slot is null, so they draw no buttons.
func RenderLiveHTML(w io.Writer, m *Map, live any) error { return render(w, m, live) }

func render(w io.Writer, m *Map, live any) error {
	b, err := json.Marshal(m) // escapes <, > and & so names cannot close the script tag
	if err != nil {
		return err
	}
	lv, err := json.Marshal(live)
	if err != nil {
		return err
	}
	fav := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(brand.Mark)))
	out := strings.NewReplacer(
		"__BUSBOY_THEME__", brand.Theme,
		"__BUSBOY_LIVE__", string(lv),
		"__BUSBOY_FAVICON__", fav,
		"__BUSBOY_MARK__", inlineSVG(brand.Mark, "mk mk-l"),
		"__BUSBOY_MARK_DARK__", inlineSVG(brand.MarkDark, "mk mk-d"),
	).Replace(template)
	_, err = io.WriteString(w, strings.Replace(out, marker, string(b), 1))
	return err
}

// Template returns the embedded template (for tests).
func Template() string { return template }

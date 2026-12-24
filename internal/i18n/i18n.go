// Package i18n is a tiny embedded message catalog (en, es) with {name}
// placeholders and one/other plurals keyed on the "count" argument.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

//go:embed locales/*.json
var files embed.FS

// Supported locales; the first is the fallback.
var Supported = []string{"en", "es"}

// Message is a plain string or a {one, other} plural.
type Message struct {
	One, Other string
}

func (m *Message) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		m.One, m.Other = s, s
		return nil
	}
	var p struct{ One, Other string }
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	if p.One == "" || p.Other == "" {
		return fmt.Errorf("plural needs one and other")
	}
	m.One, m.Other = p.One, p.Other
	return nil
}

var catalogs = map[string]map[string]Message{}

func init() {
	for _, l := range Supported {
		b, err := files.ReadFile("locales/" + l + ".json")
		if err != nil {
			panic(err)
		}
		m := map[string]Message{}
		if err := json.Unmarshal(b, &m); err != nil {
			panic("locale " + l + ": " + err.Error())
		}
		catalogs[l] = m
	}
}

// Catalog returns the raw messages for a locale (for tests).
func Catalog(lang string) map[string]Message { return catalogs[lang] }

// T renders key in lang. Missing keys fall back to English, then the key itself.
func T(lang, key string, args map[string]string) string {
	m, ok := catalogs[Normalize(lang)][key]
	if !ok {
		if m, ok = catalogs["en"][key]; !ok {
			return key
		}
	}
	s := m.Other
	if c, err := strconv.Atoi(args["count"]); err == nil && c == 1 {
		s = m.One
	}
	for k, v := range args {
		s = strings.ReplaceAll(s, "{"+k+"}", v)
	}
	return s
}

// Reason renders a reason code. args["form"] picks the variant
// reason.CODE.FORM when the catalog has one.
func Reason(lang, code string, args map[string]string) string {
	key := "reason." + code
	if f := args["form"]; f != "" {
		if _, ok := catalogs["en"][key+"."+f]; ok {
			key += "." + f
		}
	}
	return T(lang, key, args)
}

// Normalize maps "es-MX", "es_MX.UTF-8" etc. to a supported locale.
func Normalize(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(tag, "_-.@"); i >= 0 {
		tag = tag[:i]
	}
	for _, l := range Supported {
		if tag == l {
			return l
		}
	}
	return ""
}

// Detect picks the locale: flag, BUSBOY_LANG, LC_ALL, LC_MESSAGES, LANG,
// macOS AppleLanguages, else en.
func Detect(flag string) string {
	for _, v := range []string{flag, os.Getenv("BUSBOY_LANG"), os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG")} {
		if l := Normalize(v); l != "" {
			return l
		}
	}
	if out, err := exec.Command("defaults", "read", "-g", "AppleLanguages").Output(); err == nil {
		for _, f := range strings.FieldsFunc(string(out), func(r rune) bool { return r == '(' || r == ')' || r == ',' || r == '"' || r == '\n' || r == ' ' }) {
			if l := Normalize(f); l != "" {
				return l
			}
			break
		}
	}
	return "en"
}

// Size formats bytes in 1000-based units with the locale's decimal mark.
func Size(lang string, n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	s := strconv.FormatFloat(f, 'f', 1, 64)
	if i == 0 {
		s = strconv.FormatInt(n, 10)
	}
	if Normalize(lang) == "es" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s + " " + units[i]
}

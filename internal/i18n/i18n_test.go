package i18n

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func placeholders(s string) string {
	m := regexp.MustCompile(`\{[a-z]+\}`).FindAllString(s, -1)
	sort.Strings(m)
	return strings.Join(m, ",")
}

// Spanish is optional. A key missing from es is fine (it falls back
// to English). What must hold: es has no keys English lacks, and any
// translation that exists keeps the same placeholders.
func TestL10NSpanishMayLagButMustNotDrift(t *testing.T) {
	en, es := Catalog("en"), Catalog("es")
	missing := 0
	for k := range en {
		if _, ok := es[k]; !ok {
			missing++
		}
	}
	t.Logf("%d of %d keys have no Spanish yet (falls back to English)", missing, len(en))
	for k, w := range es {
		v, ok := en[k]
		if !ok {
			t.Errorf("es has key %s that en lacks", k)
			continue
		}
		if placeholders(v.Other) != placeholders(w.Other) || placeholders(v.One) != placeholders(w.One) {
			t.Errorf("placeholder mismatch in %s", k)
		}
	}
}

// A key with no Spanish string renders the English one.
func TestL10NMissingSpanishFallsBackToEnglish(t *testing.T) {
	en, es := Catalog("en"), Catalog("es")
	for k := range en {
		if _, ok := es[k]; ok {
			continue
		}
		args := map[string]string{"count": "2", "path": "/x", "total": "1", "files": "1", "secs": "1", "html": "1", "removable": "1", "review": "1", "detail": "d"}
		if T("es", k, args) != T("en", k, args) {
			t.Fatalf("%s did not fall back to English", k)
		}
		return
	}
	t.Skip("every key has a Spanish string")
}

// Every key referenced in code (and every reason code) exists in
// the English catalog, which is the base language.
func TestL10NEveryReferencedKeyExists(t *testing.T) {
	keyRe := regexp.MustCompile(`"((?:ui|config\.err|verdict)\.[a-z_.]+)"`)
	codeRe := regexp.MustCompile(`=\s+"([A-Z_]{4,})"`)
	root := filepath.Join("..", "..")
	n := 0
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, _ := os.ReadFile(p)
		for _, m := range keyRe.FindAllStringSubmatch(string(b), -1) {
			if strings.HasSuffix(m[1], ".") {
				continue
			}
			n++
			if _, ok := Catalog("en")[m[1]]; !ok {
				t.Errorf("%s: missing English key %s", p, m[1])
			}
		}
		if strings.HasSuffix(p, filepath.Join("core", "model.go")) {
			for _, m := range codeRe.FindAllStringSubmatch(string(b), -1) {
				n++
				if _, ok := Catalog("en")["reason."+m[1]]; !ok {
					t.Errorf("missing reason.%s", m[1])
				}
			}
		}
		return nil
	})
	for _, v := range []string{"removable", "review", "keep", "report_only"} {
		if _, ok := Catalog("en")["verdict."+v]; !ok {
			t.Errorf("missing verdict.%s", v)
		}
	}
	if n < 20 {
		t.Fatalf("only found %d keys; scanner broken", n)
	}
}

func TestL10NPluralsLocaleAndSize(t *testing.T) {
	if got := T("es", "reason.UNIQUE_COMMITS", map[string]string{"count": "1"}); got != "1 commit existe solo en esta Mac" {
		t.Error(got)
	}
	if got := T("en", "reason.UNIQUE_COMMITS", map[string]string{"count": "3"}); got != "3 commits exist only on this Mac" {
		t.Error(got)
	}
	if Normalize("es_MX.UTF-8") != "es" || Normalize("es-MX") != "es" || Normalize("fr") != "" {
		t.Error("normalize")
	}
	t.Setenv("BUSBOY_LANG", "es-MX")
	if Detect("") != "es" || Detect("en") != "en" {
		t.Error("detect")
	}
	if Size("en", 1_500_000_000) != "1.5 GB" || Size("es", 1_500_000_000) != "1,5 GB" {
		t.Error(Size("en", 1_500_000_000), Size("es", 1_500_000_000))
	}
}

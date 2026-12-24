package chosen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
)

func refusalHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"Library/Keychains", "Library/Application Support/com.apple.TCC", "Library/Application Support/SomeApp",
		"Library/Caches/foo", ".ssh", ".busboy", "Library/Developer/Xcode/DerivedData/App-abc", "notes"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// A folder that holds a refused location is refused, naming it;
// folders beside the refused ones stay allowed.
func TestFolderHoldingProtectedDataIsRefused(t *testing.T) {
	home := refusalHome(t)
	why := Refusal(filepath.Join(home, "Library/Application Support"), home)
	if !strings.Contains(why, "holds ~/Library/Application Support/com.apple.TCC") {
		t.Fatalf("Application Support: %q", why)
	}
	for _, ok := range []string{"Library/Application Support/SomeApp", "Library/Caches/foo", "Library/Developer/Xcode/DerivedData/App-abc", "notes/x"} {
		if why := Refusal(filepath.Join(home, ok), home); why != "" {
			t.Fatalf("%s should be allowed: %q", ok, why)
		}
	}
}

// On a case-insensitive volume every refusal ignores case.
func TestRefusalsIgnoreCaseOnCaseInsensitiveVolume(t *testing.T) {
	home := refusalHome(t)
	if !core.CaseInsensitive(home) {
		// A case-sensitive volume: another spelling is another path.
		if why := Refusal(filepath.Join(home, "Library/keychains/x"), home); why != "" {
			t.Fatalf("case-sensitive volume refused a different path: %q", why)
		}
		t.Skip("the temp folder's volume is case-sensitive")
	}
	for _, p := range []string{"Library/keychains", "LIBRARY/Keychains/login.keychain-db", ".SSH", ".SSH/id_test", ".BUSBOY", ".Busboy/holding",
		"library/application support/COM.APPLE.TCC/TCC.db", "Library/application support", "Library/containers/com.app", "library/developer/foo"} {
		if why := Refusal(filepath.Join(home, p), home); why == "" {
			t.Fatalf("%s was not refused", p)
		}
	}
	if why := Refusal(strings.ToUpper(home), home); why == "" {
		t.Fatal("home in another case was not refused")
	}
	// TrueCase gives the stored spelling.
	if got := core.TrueCase(filepath.Join(home, "library/KEYCHAINS")); got != filepath.Join(home, "Library/Keychains") {
		t.Fatalf("TrueCase: %s", got)
	}
	if p, _, err := Resolve(filepath.Join(home, ".SSH")); err != nil || p != filepath.Join(home, ".ssh") {
		t.Fatalf("Resolve .SSH: %s %v", p, err)
	}
}

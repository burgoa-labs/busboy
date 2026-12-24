package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// VOL-TOPS: top folders on a volume are sized biggest first, loose files are
// grouped, and the walk never leaves the volume's own folders.
func TestTopsSizesTopFolders(t *testing.T) {
	root := t.TempDir()
	write := func(p string, n int) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), make([]byte, n), 0o644)
	}
	write("Movies/a.mov", 3<<20)
	write("Photos/b.jpg", 1<<20)
	write("loose.bin", 512<<10)
	os.Symlink("/", filepath.Join(root, "escape"))
	top, _ := Tops(context.Background(), root, 8)
	vt := VolumeTop{Top: top}
	if len(vt.Top) < 2 || vt.Top[0].Name != "Movies" || vt.Top[1].Name != "Photos" {
		t.Fatalf("tops: %+v", vt.Top)
	}
	for _, f := range vt.Top {
		if f.Name == "escape" {
			t.Fatal("followed a symlink out of the volume")
		}
		if f.Bytes > 64<<20 {
			t.Fatalf("%s counted %d bytes, walked outside the volume", f.Name, f.Bytes)
		}
	}
}

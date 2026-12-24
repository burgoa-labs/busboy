package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/burgoa-labs/busboy/internal/core"
)

func sampleInputs(t *testing.T) Inputs {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sz := map[string]Size{}
	set := func(p string, s Size) { sz[filepath.Clean(core.ExpandHome(p))] = s }
	set("/Applications", Size{Bytes: 30_000_000_000})
	set("~/Applications", Size{Bytes: 500_000_000})
	set("~/Documents", Size{Bytes: 25_000_000_000})
	set("~/Desktop", Size{Bytes: 1_000_000_000})
	set("~/Downloads", Size{Bytes: 6_000_000_000})
	set("~/Library/Developer", Size{Bytes: 3_000_000_000})
	set("/Library/Developer", Size{Missing: true})
	set("~/Library/Mail", Size{Unreadable: true})
	set("~/Library/Messages", Size{Unreadable: true})
	set("~/Pictures", Size{Bytes: 2_000_000_000})
	set("~/Library/Mobile Documents", Size{Bytes: 50_000_000})
	return Inputs{
		Volumes: []Volume{
			{Name: "Macintosh HD", Mount: "/", Boot: true, Kind: "internal", Capacity: 500_000_000_000, Free: 180_000_000_000, Purgeable: 2_000_000_000, Used: 318_000_000_000},
			{Name: "External", Mount: "/Volumes/External", Kind: "external", Capacity: 1_000_000_000_000, Free: 750_000_000_000, Used: 250_000_000_000},
		},
		BootAPFS: []APFSVolume{
			{"Macintosh HD", []string{"System"}, 12_000_000_000},
			{"Preboot", []string{"Preboot"}, 8_000_000_000},
			{"Recovery", []string{"Recovery"}, 1_500_000_000},
			{"Update", []string{"Update"}, 100_000_000},
			{"Data", []string{"Data"}, 290_000_000_000},
			{"VM", []string{"VM"}, 2_000_000_000},
		},
		Sizes: sz,
	}
}

// Categories add up exactly to the startup disk's used space, with
// System Data as the remainder; macOS comes from the APFS system volumes.
func TestStorageCategoriesSumToUsed(t *testing.T) {
	r := Compose(sampleInputs(t))
	var sum int64
	got := map[string]Category{}
	for _, c := range r.Categories {
		sum += c.Bytes
		got[c.ID] = c
		if c.Bytes < 0 {
			t.Fatalf("%s is negative", c.ID)
		}
	}
	if sum != r.BootUsed || r.BootUsed != 318_000_000_000 {
		t.Fatalf("categories sum %d, used %d", sum, r.BootUsed)
	}
	if got["macos"].Bytes != 12_000_000_000+8_000_000_000+1_500_000_000+100_000_000 || got["macos"].Basis != Measured {
		t.Fatalf("macOS = %+v", got["macos"])
	}
	if got["system_data"].Basis != Remainder {
		t.Fatal("System Data must be the remainder")
	}
	if got["applications"].Bytes != 30_500_000_000 || got["applications"].Basis != Estimated {
		t.Fatalf("applications = %+v", got["applications"])
	}
	if got["mail"].Basis != NotMeasured || got["mail"].Bytes != 0 || got["mail"].Note == "" {
		t.Fatalf("protected Mail should be called out, not counted: %+v", got["mail"])
	}
	if len(got) != 9 {
		t.Fatalf("want 9 macOS categories, got %d", len(got))
	}
}

// Estimates larger than used space never produce a negative System Data.
func TestStorageRemainderNeverNegative(t *testing.T) {
	in := sampleInputs(t)
	in.Volumes[0].Used = 10_000_000_000
	r := Compose(in)
	for _, c := range r.Categories {
		if c.ID == "system_data" && c.Bytes != 0 {
			t.Fatalf("system data = %d", c.Bytes)
		}
	}
	if len(r.Notes) == 0 {
		t.Fatal("overshoot must be explained")
	}
}

// DU refuses a path on another device and measures a plain folder.
func TestStorageDUStaysOnDevice(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a"), make([]byte, 10_000), 0o644)
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "b"), make([]byte, 20_000), 0o644)
	os.Link(filepath.Join(dir, "sub", "b"), filepath.Join(dir, "b2"))
	s := DU(context.Background(), dir, DeviceOf(dir))
	if s.Missing || s.Unreadable || s.Bytes < 30_000 || s.Bytes > 60_000 {
		t.Fatalf("du = %+v", s)
	}
	if s := DU(context.Background(), dir, DeviceOf(dir)+12345); !s.Missing {
		t.Fatal("a path on another device must be refused")
	}
}

// The plist reader handles what diskutil prints.
func TestStoragePlist(t *testing.T) {
	v, err := ParsePlist(`<?xml version="1.0"?><plist version="1.0"><dict><key>VolumeName</key><string>Macintosh HD</string><key>Internal</key><true/><key>Size</key><integer>500000000000</integer><key>Roles</key><array><string>System</string></array></dict></plist>`)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if m["VolumeName"] != "Macintosh HD" || m["Internal"] != true || m["Size"].(int64) != 500000000000 || len(m["Roles"].([]any)) != 1 {
		t.Fatalf("%v", m)
	}
}

package core

import (
	"fmt"
	"sync/atomic"
	"time"
)

// Meter counts the files and bytes busboy has sized so far, so spinners can
// show live progress ("12,345 files · 3.2 GB · 410 MB/s"). Bytes are on-disk
// sizes taken from file metadata; busboy never reads file contents.
type Meter struct{ files, bytes atomic.Int64 }

// Read is the process-wide meter that Measure and the disk map walk feed.
var Read Meter

// Add counts files and bytes.
func (m *Meter) Add(files, bytes int64) {
	m.files.Add(files)
	m.bytes.Add(bytes)
}

// Load returns the totals so far.
func (m *Meter) Load() (files, bytes int64) { return m.files.Load(), m.bytes.Load() }

// MeterMark is a starting point; Since reports progress made after it.
type MeterMark struct {
	Files, Bytes int64
	At           time.Time
}

// Mark records the meter's current totals.
func (m *Meter) Mark() MeterMark {
	f, b := m.Load()
	return MeterMark{Files: f, Bytes: b, At: time.Now()}
}

// Since returns files, bytes and bytes per second counted after mk.
func (m *Meter) Since(mk MeterMark) (files, bytes int64, rate float64) {
	f, b := m.Load()
	files, bytes = f-mk.Files, b-mk.Bytes
	if secs := time.Since(mk.At).Seconds(); secs > 0.2 {
		rate = float64(bytes) / secs
	}
	return files, bytes, rate
}

// HumanBytes formats a byte count with decimal units: 512 B, 3.4 KB, 12.5 MB, 1.21 GB.
func HumanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	f, i := float64(n), 0
	for f >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d B", n)
	case f >= 100:
		return fmt.Sprintf("%.0f %s", f, units[i])
	case f >= 10:
		return fmt.Sprintf("%.1f %s", f, units[i])
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}

// ProgressText is the shared live suffix: "12,345 files · 3.21 GB · 410 MB/s".
// It is empty until something has been counted.
func (m *Meter) ProgressText(mk MeterMark) string {
	files, bytes, rate := m.Since(mk)
	if files <= 0 && bytes <= 0 {
		return ""
	}
	s := commas(files) + " files · " + HumanBytes(bytes)
	if rate > 0 {
		s += " · " + HumanBytes(int64(rate)) + "/s"
	}
	return s
}

func commas(n int64) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return s
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

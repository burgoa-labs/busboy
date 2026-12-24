package main

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/burgoa-labs/busboy/internal/config"
	"github.com/burgoa-labs/busboy/internal/stats"
)

// attachStats adds the lifetime stats to a map page.
func attachStats(m interface{ setStats(any) }) {}

func statsForPage() stats.Stats { return stats.Build(time.Now()) }

// writeStatsHTML writes the map page (Storage, Everything, By type and Stats)
// with the Stats tab selected via #stats.
func statsHTML(st stats.Stats) ([]byte, error) {
	home, _ := os.UserHomeDir()
	cfg, err := config.Load("")
	if err != nil {
		return nil, err
	}
	_ = context.Background()
	col, err := collect(home, cfg, true, nil, "en", 6, 90*time.Second, startSpinner(io.Discard, ""))
	if err != nil {
		return nil, err
	}
	col.m.Stats = st
	return mapHTML(col.m, "", true)
}

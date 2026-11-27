package telemetry

import (
	"fmt"
	"runtime"
	"time"
)

// Snapshot captures process memory and runtime resource telemetry.
type Snapshot struct {
	Timestamp     time.Time `json:"timestamp"`
	RSSBytes      uint64    `json:"rss_bytes"`
	RSSMB         float64   `json:"rss_mb"`
	HeapAllocMB   float64   `json:"heap_alloc_mb"`
	SysMB         float64   `json:"sys_mb"`
	Goroutines    int       `json:"goroutines"`
	WithinCeiling bool      `json:"within_ceiling"`
	CeilingMB     float64   `json:"ceiling_mb"`
}

const DefaultCeilingMB = 25.0

// Sample collects the current Go runtime and OS process RSS metrics.
func Sample(ceilingMB float64) Snapshot {
	if ceilingMB <= 0 {
		ceilingMB = DefaultCeilingMB
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	rss := readProcessRSSBytes()
	if rss == 0 {
		rss = ms.HeapInuse + ms.StackInuse
	}
	rssMB := float64(rss) / (1024 * 1024)

	return Snapshot{
		Timestamp:     time.Now().UTC(),
		RSSBytes:      rss,
		RSSMB:         rssMB,
		HeapAllocMB:   float64(ms.HeapAlloc) / (1024 * 1024),
		SysMB:         float64(ms.Sys) / (1024 * 1024),
		Goroutines:    runtime.NumGoroutine(),
		WithinCeiling: rssMB <= ceilingMB,
		CeilingMB:     ceilingMB,
	}
}

// Format returns a compact human-readable memory line.
func (s Snapshot) Format() string {
	status := "OK"
	if !s.WithinCeiling {
		status = "OVER_BUDGET"
	}
	return fmt.Sprintf("RSS: %.2f MB / %.0f MB [%s] (heap: %.2f MB, goroutines: %d)",
		s.RSSMB, s.CeilingMB, status, s.HeapAllocMB, s.Goroutines)
}

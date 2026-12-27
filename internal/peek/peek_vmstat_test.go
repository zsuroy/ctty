package peek

import (
	"math"
	"strings"
	"testing"
)

// vmStatSample is the shape of `vm_stat` output on macOS. The cumulative
// counters (faults, zero filled, copy-on-write, ...) must not be mistaken for
// current page usage when converting the output to memory totals.
const vmStatSample = `Mach Virtual Memory Statistics: (page size of 4096 bytes)
Pages free:                                25600.
Pages active:                              51200.
Pages inactive:                            25600.
Pages speculative:                          5120.
Pages throttled:                              0.
Pages wired down:                         12800.
Pages purgeable:                            1024.
"Translation faults":                   12345678.
Pages copy-on-write:                      765432.
Pages zero filled:                       2345678.
Pages reactivated:                         12345.
Pages purged:                              6789.
File-backed pages:                         20480.
Anonymous pages:                           61440.
Pages stored in compressor:                    0.
Pages occupied by compressor:               2560.
Swapins:                                     1234.
Swapouts:                                     567.
`

func TestParseHostStatsVMStat(t *testing.T) {
	// macOS uptime uses "load averages:" with space-separated values; the
	// rest of the probe falls back from `free -m` to `vm_stat`.
	output := ` 14:23:45 up 12 days,  3:14,  2 users,  load averages: 0.15 0.25 0.30
---
` + vmStatSample + `---
Filesystem      Size  Used Avail Use% Mounted on
/dev/disk1s1     500G  200G  280G  42% /
`
	stats := ParseHostStats(output)

	// Total pages = free + active + inactive + speculative + wired +
	// compressor = 122880 pages * 4096 bytes = 480 MB.
	// Used pages = active + wired + compressor = 66560 pages = 260 MB.
	if stats.MemTotalMB != 480 {
		t.Errorf("MemTotalMB = %d, want 480 (vm_stat pages must be converted)", stats.MemTotalMB)
	}
	if stats.MemUsedMB != 260 {
		t.Errorf("MemUsedMB = %d, want 260", stats.MemUsedMB)
	}
	if math.Abs(stats.MemPercent-260.0/480.0*100.0) > 0.01 {
		t.Errorf("MemPercent = %f, want %f", stats.MemPercent, 260.0/480.0*100.0)
	}

	// The other two sections must still parse normally.
	if stats.Load1 != "0.15" || stats.Load5 != "0.25" || stats.Load15 != "0.30" {
		t.Errorf("unexpected loads: %q, %q, %q", stats.Load1, stats.Load5, stats.Load15)
	}
	if stats.Uptime != "12 days,  3:14" || stats.Users != "2" {
		t.Errorf("unexpected uptime/users: %q, %q", stats.Uptime, stats.Users)
	}
	if stats.DiskTotal != "500G" || stats.DiskPercent != 42.0 {
		t.Errorf("unexpected disk stats: %q, %f", stats.DiskTotal, stats.DiskPercent)
	}
}

func TestParseVMStatSummaryPageSizesAndCounters(t *testing.T) {
	t.Run("16K pages from Apple Silicon", func(t *testing.T) {
		section := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                 5120.
Pages active:                               10240.
Pages inactive:                              5120.
Pages speculative:                           1024.
Pages wired down:                            2560.
Pages occupied by compressor:                 512.
`
		total, used := parseVMStatSummary(section)
		// 24576 pages * 16384 / 1MiB = 384 MB; used 13312 pages = 208 MB.
		if total != 384 || used != 208 {
			t.Fatalf("parseVMStatSummary = (%d, %d), want (384, 208)", total, used)
		}
	})

	t.Run("missing page size falls back to 4K and ignores counters", func(t *testing.T) {
		section := strings.Replace(vmStatSample, " (page size of 4096 bytes)", "", 1)
		total, used := parseVMStatSummary(section)
		if total != 480 || used != 260 {
			t.Fatalf("parseVMStatSummary = (%d, %d), want (480, 260)", total, used)
		}
	})

	t.Run("no page counters yields no memory metrics", func(t *testing.T) {
		section := "Mach Virtual Memory Statistics: (page size of 4096 bytes)\nSomething else: 123.\n"
		if total, used := parseVMStatSummary(section); total != 0 || used != 0 {
			t.Fatalf("parseVMStatSummary = (%d, %d), want (0, 0)", total, used)
		}
	})
}

func TestParseHostStatsPrefersFreeOverVMStat(t *testing.T) {
	// `free -m` is authoritative if both snippets are somehow present; the
	// vm_stat fallback must not overwrite an already parsed memory row.
	output := `uptime
---
Mem:            8192        4096        2048         128        2048        3800
` + vmStatSample + `---
df output
`
	stats := ParseHostStats(output)
	if stats.MemTotalMB != 8192 || stats.MemUsedMB != 4096 {
		t.Fatalf("memory = %d/%d MB, want 8192/4096 (free -m should win)", stats.MemUsedMB, stats.MemTotalMB)
	}
}

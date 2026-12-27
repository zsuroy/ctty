package peek

import "testing"

// dfWrapProbe is the shape of `df -h /` when the root filesystem has a long
// name (common with LVM/dm-crypt/overlay mounts): coreutils wraps the
// Filesystem column onto its own line, so the figures land in a separate
// 5-column row with no filesystem name — "Size Used Avail Use% Mounted on".
const dfWrapProbe = ` 12:00:01 up 1 day,  1:00,  1 user,  load average: 0.10, 0.20, 0.30
---
Mem:            8192        4096        2048         128        2048        3800
---
Filesystem                                                        Size  Used Avail Use% Mounted on
/dev/mapper/vg0-var-lib-containers-overlay2-some-really-long-device-name
                                                                  50G   20G   28G  42% /
`

func TestParseHostStatsWrappedDiskRow(t *testing.T) {
	stats := ParseHostStats(dfWrapProbe)
	if stats.DiskTotal != "50G" {
		t.Errorf("DiskTotal = %q, want 50G", stats.DiskTotal)
	}
	if stats.DiskUsed != "20G" {
		t.Errorf("DiskUsed = %q, want 20G", stats.DiskUsed)
	}
	if stats.DiskAvail != "28G" {
		t.Errorf("DiskAvail = %q, want 28G", stats.DiskAvail)
	}
	if stats.DiskPercent != 42.0 {
		t.Errorf("DiskPercent = %f, want 42", stats.DiskPercent)
	}
}

// Both shapes `df -h /` can emit for the root mount must parse identically:
// the ordinary single 6-column row, and the wrapped form where the long
// device name sits on a line of its own above a 5-column figures row.
func TestParseHostStatsDiskRowShapes(t *testing.T) {
	const header = "Filesystem      Size  Used Avail Use% Mounted on\n"
	for _, tc := range []struct {
		name, row string
	}{
		{"single-line", "/dev/sda1        50G   20G   28G  42% /\n"},
		{"wrapped", "/dev/mapper/a-very-long-device-name-that-wraps\n" +
			"                                                                  50G   20G   28G  42% /\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := ParseHostStats("uptime\n---\nMem: 1 1 1\n---\n" + header + tc.row)
			if stats.DiskTotal != "50G" || stats.DiskUsed != "20G" || stats.DiskAvail != "28G" || stats.DiskPercent != 42.0 {
				t.Fatalf("disk = %q/%q/%q %f, want 50G/20G/28G 42", stats.DiskTotal, stats.DiskUsed, stats.DiskAvail, stats.DiskPercent)
			}
		})
	}
}

package peek

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
)

// HostStats holds parsed health & resource metrics for an SSH host.
type HostStats struct {
	Uptime      string  `json:"uptime"`
	Users       string  `json:"users"`
	Load1       string  `json:"load1"`
	Load5       string  `json:"load5"`
	Load15      string  `json:"load15"`
	MemTotalMB  int     `json:"mem_total_mb"`
	MemUsedMB   int     `json:"mem_used_mb"`
	MemPercent  float64 `json:"mem_percent"`
	DiskTotal   string  `json:"disk_total"`
	DiskUsed    string  `json:"disk_used"`
	DiskAvail   string  `json:"disk_avail"`
	DiskPercent float64 `json:"disk_percent"`
	RawOutput   string  `json:"raw_output,omitempty"`
}

var (
	reLoadAverage = regexp.MustCompile(`load average[s]?:\s*([0-9.]+)[,\s]+([0-9.]+)[,\s]+([0-9.]+)`)
	reUptime      = regexp.MustCompile(`up\s+(\d+\s+days?,\s*[^,]+|[^,]+)`)
	reUsers       = regexp.MustCompile(`(\d+)\s+users?`)
)

// ParseHostStats parses output of:
// uptime 2>/dev/null; echo "---"; free -m 2>/dev/null || vm_stat 2>/dev/null; echo "---"; df -h / 2>/dev/null
func ParseHostStats(output string) *HostStats {
	stats := &HostStats{RawOutput: strings.TrimSpace(output)}
	sections := strings.Split(output, "---")

	// Section 1: Uptime & Load
	if len(sections) > 0 {
		upLine := sections[0]
		if m := reLoadAverage.FindStringSubmatch(upLine); len(m) >= 4 {
			stats.Load1 = m[1]
			stats.Load5 = m[2]
			stats.Load15 = m[3]
		}
		if m := reUptime.FindStringSubmatch(upLine); len(m) >= 2 {
			stats.Uptime = strings.TrimSpace(m[1])
		}
		if m := reUsers.FindStringSubmatch(upLine); len(m) >= 2 {
			stats.Users = m[1]
		}
	}

	// Section 2: Memory — `free -m` on Linux, `vm_stat` on macOS.
	if len(sections) > 1 {
		parsed := false
		for _, line := range strings.Split(sections[1], "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 3 && strings.HasPrefix(fields[0], "Mem:") {
				if total, err := strconv.Atoi(fields[1]); err == nil && total > 0 {
					stats.MemTotalMB = total
					if used, err := strconv.Atoi(fields[2]); err == nil {
						stats.MemUsedMB = used
						stats.MemPercent = float64(used) / float64(total) * 100.0
					}
					parsed = true
				}
				break
			}
		}
		if !parsed {
			total, used := parseVMStatSummary(sections[1])
			if total > 0 {
				stats.MemTotalMB = total
				stats.MemUsedMB = used
				stats.MemPercent = float64(used) / float64(total) * 100.0
			}
		}
	}

	// Section 3: Disk (df -h /)
	if len(sections) > 2 {
		for _, line := range strings.Split(sections[2], "\n") {
			fields := strings.Fields(line)
			// Anchor on the Use% column instead of assuming fixed offsets. When
			// `df` wraps a long filesystem name onto a line of its own, the
			// figures arrive in a second row with no device column ("Size Used
			// Avail Use% Mounted"), shifting every value one field left. Reading
			// fields[1..4] there reported the used space as the total and left
			// DiskPercent at 0 because fields[4] was the mount point.
			pctIdx := -1
			for i, f := range fields {
				if strings.HasSuffix(f, "%") {
					pctIdx = i
					break
				}
			}
			// Need Size/Used/Avail before the percentage and a mount after it.
			if pctIdx < 3 || pctIdx+1 >= len(fields) {
				continue
			}
			// The probe is `df -h /`; keep the legacy "first column is itself a
			// mount path" check as a fallback for unusual df layouts.
			if fields[pctIdx+1] != "/" && !strings.HasSuffix(fields[0], "/") {
				continue
			}
			pct, err := strconv.ParseFloat(strings.TrimSuffix(fields[pctIdx], "%"), 64)
			if err != nil {
				continue
			}
			stats.DiskTotal = fields[pctIdx-3]
			stats.DiskUsed = fields[pctIdx-2]
			stats.DiskAvail = fields[pctIdx-1]
			stats.DiskPercent = pct
			break
		}
	}

	return stats
}

var (
	reVMStatPageSize = regexp.MustCompile(`page size of\s+(\d+)\s+bytes`)
	reVMStatCounter  = regexp.MustCompile(`^Pages\s+([^:]+):\s*([0-9][0-9,]*)`)
)

// parseVMStatSummary converts a macOS `vm_stat` section into total/used
// megabytes. Only current page categories are counted — cumulative counters
// such as "Pages zero filled" or "Translation faults" must not inflate memory.
// Total pages = free + active + inactive + speculative + wired down +
// occupied by compressor + throttled; "purgeable" is already included in
// inactive, and "stored in compressor" is a subset of "occupied by compressor",
// so neither is counted twice. Used = total minus immediately reclaimable
// pages (free + inactive + speculative), matching Activity Monitor's
// app/wired/compressed breakdown closely enough for a health peek.
func parseVMStatSummary(section string) (totalMB, usedMB int) {
	pageSize := int64(4096) // vm_stat prints its page size; 4K is a safe fallback.
	if m := reVMStatPageSize.FindStringSubmatch(section); len(m) == 2 {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n > 0 {
			pageSize = n
		}
	}

	pages := make(map[string]int64)
	for _, line := range strings.Split(section, "\n") {
		m := reVMStatCounter.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 3 {
			continue
		}
		n, err := strconv.ParseInt(strings.ReplaceAll(m[2], ",", ""), 10, 64)
		if err != nil {
			continue
		}
		pages[strings.ToLower(strings.TrimSpace(m[1]))] = n
	}

	var totalPages, availablePages int64
	for _, key := range []string{"free", "active", "inactive", "speculative", "wired down", "occupied by compressor", "throttled"} {
		totalPages += pages[key]
	}
	for _, key := range []string{"free", "inactive", "speculative"} {
		availablePages += pages[key]
	}
	if totalPages <= 0 {
		return 0, 0
	}
	usedPages := totalPages - availablePages
	if usedPages < 0 {
		usedPages = 0
	}

	toMB := func(p int64) int {
		return int((p*pageSize + 512*1024) / (1024 * 1024)) // round to nearest MB
	}
	return toMB(totalPages), toMB(usedPages)
}

// RenderProgressBar formats a visual progress bar e.g. [████████░░░░░░░░] 48.0%
func RenderProgressBar(percent float64, barWidth int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	if barWidth <= 0 {
		barWidth = 16
	}

	filledLen := int(percent / 100.0 * float64(barWidth))
	if filledLen > barWidth {
		filledLen = barWidth
	}
	emptyLen := barWidth - filledLen

	var color lipgloss.Color
	switch {
	case percent >= 85:
		color = lipgloss.Color("9") // Red
	case percent >= 70:
		color = lipgloss.Color("11") // Yellow
	default:
		color = lipgloss.Color("10") // Green
	}

	filledStyle := lipgloss.NewStyle().Foreground(color)
	emptyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8"))

	bar := filledStyle.Render(strings.Repeat("█", filledLen)) +
		emptyStyle.Render(strings.Repeat("░", emptyLen))

	return fmt.Sprintf("[%s] %5.1f%%", bar, percent)
}

// FormatError cleans terminal escape codes and control characters from error output.
func FormatError(err error, raw string) string {
	if err == nil {
		return ""
	}
	detail := strings.Join(strings.Fields(ansi.Strip(raw)), " ")
	detail = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, detail)
	runes := []rune(detail)
	if len(runes) > 512 {
		detail = "…" + string(runes[len(runes)-512:])
	}
	if detail == "" {
		return err.Error()
	}
	return err.Error() + ": " + detail
}

// BuildSSHEnv constructs the environment for SSH probe commands, injecting
// SSH_ASKPASS variables when a saved password exists for the host. It strips
// any stale askpass values inherited from the shell first so ctty's are the
// only ones the child ssh process sees.
func BuildSSHEnv(hostName, configFile string) []string {
	return credential.AskpassEnv(os.Environ(), hostName, configFile, false)
}

// AskpassAuthOptions returns the ssh options required when ctty's built-in
// askpass helper was installed in env (SSH_ASKPASS_REQUIRE=force). OpenSSH's
// BatchMode=yes disables the password and keyboard-interactive auth methods
// outright (authmethod_is_enabled), so SSH_ASKPASS can never be consulted
// while it is set. Only relax BatchMode when a password helper is present;
// NumberOfPasswordPrompts=1 avoids repeated wrong-password attempts against
// the remote server. Returns nil when no askpass password is available, so
// callers can keep their own default authentication behaviour.
func AskpassAuthOptions(env []string) []string {
	return credential.AskpassAuthOptions(env)
}

// sshAuthOptions keeps the probe non-interactive while still allowing ctty's
// built-in askpass to answer for a host with a saved password.
func sshAuthOptions(env []string) []string {
	return credential.SSHAuthOptions(env)
}

// FetchHostStats executes a remote probe to collect health metrics from an SSH host.
func FetchHostStats(ctx context.Context, host config.SSHHost, configFile string, timeout time.Duration) (*HostStats, string, error) {
	if timeout <= 0 {
		timeout = 7 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var args []string
	if configFile != "" {
		args = append(args, "-F", configFile)
	}
	if host.Port != "" && host.Port != "22" {
		args = append(args, "-p", host.Port)
	}
	if host.Identity != "" {
		args = append(args, "-i", host.Identity)
	}
	if host.ProxyJump != "" {
		args = append(args, "-J", host.ProxyJump)
	}
	timeoutSec := int(timeout.Seconds())
	if timeoutSec < 1 {
		timeoutSec = 1
	}
	env := BuildSSHEnv(host.Name, configFile)
	args = append(args,
		"-o", fmt.Sprintf("ConnectTimeout=%d", timeoutSec),
		"-o", "StrictHostKeyChecking=accept-new",
	)
	args = append(args, sshAuthOptions(env)...)

	target := host.Name
	if host.Hostname != "" && host.Hostname != host.Name {
		if host.User != "" {
			target = fmt.Sprintf("%s@%s", host.User, host.Hostname)
		} else {
			target = host.Hostname
		}
	} else if host.User != "" {
		target = fmt.Sprintf("%s@%s", host.User, host.Name)
	}
	args = append(args, "--", target)

	probeScript := `uptime 2>/dev/null; echo "---"; free -m 2>/dev/null || vm_stat 2>/dev/null; echo "---"; df -h / 2>/dev/null`
	args = append(args, probeScript)

	cmd := exec.CommandContext(probeCtx, "ssh", args...)
	cmd.Env = credential.AskpassCommandEnv(env, args)

	out, err := cmd.CombinedOutput()
	raw := string(out)
	if err != nil {
		return nil, raw, err
	}
	stats := ParseHostStats(raw)
	return stats, raw, nil
}

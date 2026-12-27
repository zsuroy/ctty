package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/zsuroy/ctty/internal/connectivity"
	"github.com/zsuroy/ctty/internal/i18n"
)

// remoteSortMode selects how a remote directory listing is ordered. The local
// browser has offered this for a while; the four remote browsers were stuck
// with name-only ordering even though every protocol entry carries size and
// modification time.
type remoteSortMode int

const (
	remoteSortName remoteSortMode = iota
	remoteSortModified
	remoteSortSize
)

func (m remoteSortMode) label() string {
	switch m {
	case remoteSortModified:
		return i18n.T("sftp.col_modified")
	case remoteSortSize:
		return i18n.T("sftp.col_size")
	default:
		return i18n.T("sftp.col_name")
	}
}

// sortRemoteEntries puts directories first, then applies the selected mode,
// with a case-insensitive name as the final tie-breaker so the order is stable
// when size or mtime is missing (e.g. an FTP server that reports zero).
func sortRemoteEntries[T any](entries []T, mode remoteSortMode, isDir func(T) bool, name func(T) string, size func(T) int64, modTime func(T) time.Time) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if isDir(a) != isDir(b) {
			return isDir(a)
		}
		switch mode {
		case remoteSortModified:
			if !modTime(a).Equal(modTime(b)) {
				return modTime(a).After(modTime(b))
			}
		case remoteSortSize:
			if size(a) != size(b) {
				return size(a) > size(b)
			}
		}
		return strings.ToLower(name(a)) < strings.ToLower(name(b))
	})
}

// padDisplay right-pads s with spaces to the given terminal display width.
func padDisplay(s string, width int) string {
	w := ansi.StringWidth(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

// searchInputWidth calculates a responsive search input width based on the
// terminal width and the search prompt text.
//
// The search bar content is: prompt + textinput.View().
// textinput.View() always renders Width+1 display columns (the +1 is the cursor char).
// The search bar is wrapped in RoundedBorder (2 cols) + Padding(0,1) (2 cols),
// plus the App container's Padding(0,1) (2 cols).
// Total overhead: border(2) + search padding(2) + app padding(2) + cursor(1) = 7
func searchInputWidth(terminalWidth int, prompt string) int {
	promptWidth := ansi.StringWidth(prompt)
	overhead := 7
	w := terminalWidth - promptWidth - overhead
	if w < 5 {
		w = 5
	}
	return w
}

// lineInputWidth returns the textinput Width for the mkdir/rename/password
// line in the file browsers: the line is "  " + prompt + value, rendered
// inside a container of containerWidth columns. textinput.View() always
// renders Width+1 display columns (the +1 is the cursor char), so the
// two leading spaces, the prompt and the cursor all come out of the
// budget. The prompt passed here must already include its trailing
// space, as the line renders it.
func lineInputWidth(containerWidth int, prompt string) int {
	w := containerWidth - ansi.StringWidth(prompt) - 3
	if w < 5 {
		return 5
	}
	return w
}

// formatTimeAgo formats a time into a readable "X time ago" string
func formatTimeAgo(t time.Time) string {
	now := time.Now()
	duration := now.Sub(t)

	switch {
	case duration < time.Minute:
		seconds := int(duration.Seconds())
		if seconds <= 1 {
			return i18n.T("time.second_ago", 1)
		}
		return i18n.T("time.seconds_ago", seconds)
	case duration < time.Hour:
		minutes := int(duration.Minutes())
		if minutes == 1 {
			return i18n.T("time.minute_ago", 1)
		}
		return i18n.T("time.minutes_ago", minutes)
	case duration < 24*time.Hour:
		hours := int(duration.Hours())
		if hours == 1 {
			return i18n.T("time.hour_ago", 1)
		}
		return i18n.T("time.hours_ago", hours)
	case duration < 7*24*time.Hour:
		days := int(duration.Hours() / 24)
		if days == 1 {
			return i18n.T("time.day_ago", 1)
		}
		return i18n.T("time.days_ago", days)
	case duration < 30*24*time.Hour:
		weeks := int(duration.Hours() / (24 * 7))
		if weeks == 1 {
			return i18n.T("time.week_ago", 1)
		}
		return i18n.T("time.weeks_ago", weeks)
	case duration < 365*24*time.Hour:
		months := int(duration.Hours() / (24 * 30))
		if months == 1 {
			return i18n.T("time.month_ago", 1)
		}
		return i18n.T("time.months_ago", months)
	default:
		years := int(duration.Hours() / (24 * 365))
		if years == 1 {
			return i18n.T("time.year_ago", 1)
		}
		return i18n.T("time.years_ago", years)
	}
}

// formatConfigFile formats a config file path for display
func formatConfigFile(filePath string) string {
	if filePath == "" {
		return "Unknown"
	}
	// Show just the filename and parent directory for readability
	parts := strings.Split(filePath, "/")
	if len(parts) >= 2 {
		return fmt.Sprintf(".../%s/%s", parts[len(parts)-2], parts[len(parts)-1])
	}
	return filePath
}

// getPingStatusIndicator returns a colored circle indicator based on ping status and latency tier
func (m *Model) getPingStatusIndicator(hostName string) string {
	if m.pingManager == nil {
		return statusCircle("⚫") // Gray circle for unknown
	}

	if result, exists := m.pingManager.GetResult(hostName); exists && result != nil {
		switch result.Status {
		case connectivity.StatusOnline:
			ms := result.Duration.Milliseconds()
			if ms < 50 {
				return statusCircle("🟢") // Green (< 50ms, fast)
			} else if ms < 150 {
				return statusCircle("🟡") // Yellow (50-150ms, normal)
			}
			return statusCircle("🟠") // Orange (> 150ms, high latency)
		case connectivity.StatusOffline:
			return statusCircle("🔴") // Red circle for offline
		case connectivity.StatusConnecting:
			return statusCircle("🔵") // Blue circle for connecting
		default:
			return statusCircle("⚫") // Gray circle for unknown
		}
	}

	status := m.pingManager.GetStatus(hostName)
	switch status {
	case connectivity.StatusOnline:
		return statusCircle("🟢")
	case connectivity.StatusOffline:
		return statusCircle("🔴")
	case connectivity.StatusConnecting:
		return statusCircle("🔵")
	default:
		return statusCircle("⚫")
	}
}

// extractHostNameFromTableRow extracts the host name from the first column,
// removing the ping status indicator and multi-select checkboxes.
func extractHostNameFromTableRow(firstColumn string) string {
	s := ansi.Strip(firstColumn)
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[✓]")
	s = strings.TrimPrefix(s, "[ ]")
	s = strings.TrimSpace(s)
	parts := strings.Fields(s)
	if len(parts) >= 2 {
		// Return everything after the first part (the emoji)
		return strings.Join(parts[1:], " ")
	}
	// Fallback: if there's no space, return the trimmed string
	return s
}

// renderStatusToast formats a single-line status toast with contextual semantic icons and colors.
func renderStatusToast(msg string) string {
	icon := "✓"
	color := lipgloss.Color("10") // Green (default success)

	lower := strings.ToLower(msg)
	if strings.Contains(lower, "probing") || strings.Contains(msg, "探测") || strings.Contains(lower, "loading") || strings.Contains(msg, "正在") {
		icon = "⏳"
		color = lipgloss.Color("14") // Cyan
	} else if strings.Contains(lower, "clear") || strings.Contains(msg, "清除") {
		icon = "ℹ"
		color = lipgloss.Color("14") // Cyan
	} else if strings.Contains(lower, "no ") || strings.Contains(msg, "未设置") || strings.Contains(lower, "warning") {
		icon = "ℹ"
		color = lipgloss.Color("11") // Yellow
	} else if strings.Contains(lower, "fail") || strings.Contains(lower, "error") || strings.Contains(msg, "失败") || strings.Contains(msg, "错误") {
		icon = "✗"
		color = lipgloss.Color("9") // Red
	}

	statusStyle := lipgloss.NewStyle().
		Foreground(color).
		Bold(true)

	return statusStyle.Render(fmt.Sprintf(" %s %s", icon, msg))
}

// resetTableCursor moves a bubbles table's cursor to the first row.
//
// table.SetCursor only re-renders the rows; it never touches the
// viewport's YOffset. After the row list is replaced with a shorter one,
// the offset left over from scrolling the old list (YOffset >= 1) hides
// the first row even though the cursor is back at 0, until the user moves
// the cursor. GotoTop goes through MoveUp, which resets the offset.
func resetTableCursor(tbl *table.Model) {
	if len(tbl.Rows()) == 0 {
		return
	}
	tbl.GotoTop()
}

// syncTableViewport repairs a stale viewport offset after the rows of a
// bubbles table are replaced without moving the cursor. SetRows re-renders
// the content but never touches viewport.YOffset, so when the list shrinks
// while the cursor is still within the first page, the offset left over
// from scrolling hides the first row. Replaying the cursor movement from
// the top rebuilds the offset the same way interactive movement would.
// When the cursor is below the first page the top row is legitimately out
// of view, so the offset is left alone.
func syncTableViewport(tbl *table.Model) {
	if len(tbl.Rows()) == 0 {
		return
	}
	cur := tbl.Cursor()
	if cur < 0 || cur >= tbl.Height() {
		return
	}
	tbl.GotoTop()
	for i := 0; i < cur; i++ {
		tbl.MoveDown(1)
	}
}

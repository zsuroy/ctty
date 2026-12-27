package ui

import (
	"strings"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/connectivity"
	"github.com/zsuroy/ctty/internal/history"
	"github.com/zsuroy/ctty/internal/i18n"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
	"github.com/zsuroy/ctty/internal/version"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// SortMode defines the available sorting modes
type SortMode int

const (
	SortByName SortMode = iota
	SortByHostname
	SortByTags
	SortByLastUsed
	NumSortModes
)

// Key returns a stable, locale-independent identifier for persistence.
func (s SortMode) Key() string {
	switch s {
	case SortByHostname:
		return "hostname"
	case SortByTags:
		return "tags"
	case SortByLastUsed:
		return "last_used"
	default:
		return "name"
	}
}

// ParseSortMode maps a stored key back to a mode, defaulting to name.
func ParseSortMode(key string) SortMode {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "hostname":
		return SortByHostname
	case "tags":
		return SortByTags
	case "last_used", "recent", "last_login":
		return SortByLastUsed
	default:
		return SortByName
	}
}

func (s SortMode) String() string {
	switch s {
	case SortByName:
		return i18n.T("sort.name")
	case SortByHostname:
		return i18n.T("sort.hostname")
	case SortByTags:
		return i18n.T("sort.tags")
	case SortByLastUsed:
		return i18n.T("sort.last_login")
	default:
		return i18n.T("sort.name")
	}
}

// ViewMode defines the current view state
type ViewMode int

const (
	ViewList ViewMode = iota
	ViewAdd
	ViewEdit
	ViewMove
	ViewInfo
	ViewPortForward
	ViewHelp
	ViewFileSelector
	ViewSerial
	ViewSFTP
	ViewSettings
	ViewSnippet
	ViewUpdate
	ViewTelnet
	ViewTelnetMonitor
	ViewFTP
	ViewFTPBrowse
	ViewWebDAV
	ViewWebDAVBrowse
	ViewS3
	ViewS3Browse
	ViewLocalBrowser
	ViewSerialMonitor
)

// switchProtocolMsg requests switching to another top-level protocol view (SSH, Serial, Telnet, FTP, Local)
type switchProtocolMsg struct {
	target ViewMode
}

// reloadConfigMsg signals that the external editor has exited and config should reload
type reloadConfigMsg struct{}

// PortForwardType defines the type of port forwarding
type PortForwardType int

const (
	LocalForward PortForwardType = iota
	RemoteForward
	DynamicForward
)

func (p PortForwardType) String() string {
	switch p {
	case LocalForward:
		return "Local (-L)"
	case RemoteForward:
		return "Remote (-R)"
	case DynamicForward:
		return "Dynamic (-D)"
	default:
		return "Local (-L)"
	}
}

// Model represents the state of the user interface
type Model struct {
	table          table.Model
	searchInput    textinput.Model
	allHosts       []config.SSHHost // all parsed hosts, including hidden ones
	hosts          []config.SSHHost // visible hosts (filtered by showHidden)
	filteredHosts  []config.SSHHost
	showHidden     bool // when true, hidden-tagged hosts are shown
	searchMode     bool
	deleteMode     bool
	deleteHost     *config.SSHHost // Host to be deleted (with line number for precise targeting)
	historyManager *history.HistoryManager
	pingManager    *connectivity.PingManager
	sortMode       SortMode
	configFile     string // Path to the SSH config file

	// Application configuration
	appConfig *config.AppConfig

	// Version update information
	updateInfo     *version.UpdateInfo
	currentVersion string

	// View management
	viewMode         ViewMode
	addForm          *addFormModel
	editForm         *editFormModel
	moveForm         *moveFormModel
	infoForm         *infoFormModel
	portForwardForm  *portForwardModel
	helpForm         *helpModel
	helpPrevView     ViewMode
	fileSelectorForm *fileSelectorModel
	serialForm       *serialFormModel
	serialMonitor    *serialMonitorModel
	telnetForm       *telnetFormModel
	telnetMonitor    *telnetMonitorModel
	sftpForm         *sftpFormModel
	ftpSitesForm     *ftpSitesModel
	ftpForm          *ftpFormModel
	webdavSitesForm  *webdavSitesModel
	webdavForm       *webdavFormModel
	s3SitesForm      *s3SitesModel
	s3Form           *s3FormModel
	localBrowserForm *localBrowserModel
	settingsForm     *settingsFormModel
	snippetForm      *snippetFormModel
	updateForm       *updateFormModel

	// Terminal size and styles
	width           int
	height          int
	styles          Styles
	ready           bool
	serialOnly      bool                       // true when launched via 'ctty serial' — Esc exits instead of returning to host list
	serialForceMode string                     // CLI override for the connect UI: ModeRaw / ModeAssistant, or "" to resolve normally
	pendingSerial   *serialconfig.SerialDevice // direct connect requested by the CLI, connects on Init
	telnetOnly      bool                       // true when launched via 'ctty telnet' — same exit semantics
	// telnetForceMode is the CLI's --raw/--monitor override ('' when unset);
	// pendingTelnet is a host to dial right after Init (CLI direct connect).
	telnetForceMode string
	pendingTelnet   *telnetconfig.TelnetHost
	ftpOnly         bool // true when launched via 'ctty ftp'
	ftpFromSites    bool // browser opened from site manager (Esc returns to list)
	webdavOnly      bool // true when launched via 'ctty webdav'
	webdavFromSites bool // browser opened from site manager (Esc returns to list)
	s3Only          bool // true when launched via 'ctty s3'
	s3FromSites     bool // browser opened from site manager (Esc returns to list)

	// Error handling
	errorMessage string
	showingError bool

	// Status notification toast
	statusMessage string
	statusExpiry  time.Time

	// Tag filter drawer
	tagPickerOpen   bool
	tagPickerCursor int
	selectedTag     string

	// Multi-select state
	selectedHosts map[string]bool

	// Quick Peek state
	peekOpen    bool
	peekHost    *config.SSHHost
	peekLoading bool
	peekStats   *HostStats
	peekErr     string

	// Batch Exec state
	batchResultOpen bool
	batchRunning    bool
	batchCommand    string
	batchHostCount  int
	batchResults    []BatchResult
	batchScroll     int
}

// isHostSelected returns whether the host is currently selected.
func (m Model) isHostSelected(name string) bool {
	return m.selectedHosts[name]
}

// toggleHostSelected toggles selection of the given host name.
func (m *Model) toggleHostSelected(name string) {
	if m.selectedHosts == nil {
		m.selectedHosts = make(map[string]bool)
	}
	if m.selectedHosts[name] {
		delete(m.selectedHosts, name)
	} else {
		m.selectedHosts[name] = true
	}
}

// clearSelection clears all multi-selected hosts.
func (m *Model) clearSelection() {
	m.selectedHosts = make(map[string]bool)
}

// toggleSelectAllVisible selects all visible hosts, or clears if all are already selected.
func (m *Model) toggleSelectAllVisible() {
	hosts := m.filteredHosts
	if hosts == nil {
		hosts = m.hosts
	}
	if len(hosts) == 0 {
		return
	}
	if m.selectedHosts == nil {
		m.selectedHosts = make(map[string]bool)
	}

	allSelected := true
	for _, h := range hosts {
		if !m.selectedHosts[h.Name] {
			allSelected = false
			break
		}
	}

	if allSelected {
		for _, h := range hosts {
			delete(m.selectedHosts, h.Name)
		}
	} else {
		for _, h := range hosts {
			m.selectedHosts[h.Name] = true
		}
	}
}

// getSelectedHosts returns the list of SSHHost structs for all selected hosts.
func (m Model) getSelectedHosts() []config.SSHHost {
	if len(m.selectedHosts) == 0 {
		return nil
	}
	var res []config.SSHHost
	source := m.allHosts
	if len(source) == 0 {
		source = m.hosts
	}
	for _, h := range source {
		if m.selectedHosts[h.Name] {
			res = append(res, h)
		}
	}
	return res
}

// startPingSelectedCmd creates a command to ping only selected hosts concurrently.
func (m Model) startPingSelectedCmd() tea.Cmd {
	if m.pingManager == nil || len(m.selectedHosts) == 0 {
		return nil
	}
	var cmds []tea.Cmd
	for _, host := range m.hosts {
		if m.selectedHosts[host.Name] {
			cmds = append(cmds, pingSingleHostCmd(m.pingManager, host))
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// setStatus sets a temporary status toast notification that expires after 3 seconds.
func (m *Model) setStatus(msg string) {
	m.statusMessage = msg
	m.statusExpiry = time.Now().Add(3 * time.Second)
}

// flashError shows a transient error banner for three seconds.
func (m *Model) flashError(err error) tea.Cmd {
	m.errorMessage = err.Error()
	m.showingError = true
	return func() tea.Msg {
		time.Sleep(3 * time.Second)
		return errorMsg("clear")
	}
}

// persistSortMode saves the current host-list ordering as a preference. It
// reloads config.json through persistLayoutPreference instead of writing the
// startup copy of m.appConfig, so a failed load never overwrites preferences
// changed since startup (or defaults used after a failed startup load).
func (m *Model) persistSortMode() error {
	if m.appConfig == nil {
		return nil
	}
	key := m.sortMode.Key()
	return persistLayoutPreference(func(cfg *config.AppConfig) {
		cfg.SortMode = key
	})
}

// statusActive returns true if the status notification is currently active.
func (m Model) statusActive() bool {
	return m.statusMessage != "" && time.Now().Before(m.statusExpiry)
}

// applyVisibilityFilter returns hosts filtered according to the showHidden flag.
func (m Model) applyVisibilityFilter(hosts []config.SSHHost) []config.SSHHost {
	if m.showHidden {
		return hosts
	}
	return config.FilterVisibleHosts(hosts)
}

// updateTableStyles updates the table header border color based on focus state
func (m *Model) updateTableStyles() {
	s := table.DefaultStyles()
	s.Selected = m.styles.Selected

	if m.searchMode {
		// When in search mode, use secondary color for table header
		s.Header = s.Header.
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color(SecondaryColor)).
			BorderBottom(true).
			Bold(false)
	} else {
		// When table is focused, use primary color for table header
		s.Header = s.Header.
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color(PrimaryColor)).
			BorderBottom(true).
			Bold(false)
	}

	m.table.SetStyles(s)
}

package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/connectivity"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/i18n"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetclient"
	"github.com/zsuroy/ctty/internal/telnetconfig"
	"github.com/zsuroy/ctty/internal/ui/theme"
	"github.com/zsuroy/ctty/internal/version"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// Messages for SSH ping functionality and version checking
type (
	pingResultMsg   *connectivity.HostPingResult
	versionCheckMsg *version.UpdateInfo
	versionErrorMsg error
	errorMsg        string
)

// startPingAllCmd creates a command to ping all hosts concurrently
func (m Model) startPingAllCmd() tea.Cmd {
	if m.pingManager == nil {
		return nil
	}

	return tea.Batch(
		// Create individual ping commands for each host
		func() tea.Cmd {
			var cmds []tea.Cmd
			for _, host := range m.hosts {
				cmds = append(cmds, pingSingleHostCmd(m.pingManager, host))
			}
			if len(cmds) == 0 {
				return nil
			}
			return tea.Batch(cmds...)
		}(),
	)
}

// listenForPingResultsCmd is no longer needed since we use individual ping commands

// pingSingleHostCmd creates a command to ping a single host
func pingSingleHostCmd(pingManager *connectivity.PingManager, host config.SSHHost) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		result := pingManager.PingHost(ctx, host)
		return pingResultMsg(result)
	}
}

// checkVersionCmd creates a command to check for version updates
func checkVersionCmd(currentVersion string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		updateInfo, err := version.CheckForUpdates(ctx, currentVersion)
		if err != nil {
			return versionErrorMsg(err)
		}
		return versionCheckMsg(updateInfo)
	}
}

// Init initializes the model
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd

	// Basic initialization commands
	cmds = append(cmds, textinput.Blink)

	// Check for version updates if we have a current version and updates are enabled
	if m.currentVersion != "" && m.appConfig.IsUpdateCheckEnabled() {
		cmds = append(cmds, checkVersionCmd(m.currentVersion))
	}

	// Direct-launch modes (ctty sftp / ctty ftp <name>) need their form Init.
	if m.sftpForm != nil && m.viewMode == ViewSFTP {
		cmds = append(cmds, m.sftpForm.Init())
	}
	if m.ftpForm != nil && m.viewMode == ViewFTPBrowse {
		cmds = append(cmds, m.ftpForm.Init())
	}
	if m.webdavForm != nil && m.viewMode == ViewWebDAVBrowse {
		cmds = append(cmds, m.webdavForm.Init())
	}
	if m.s3Form != nil && m.viewMode == ViewS3Browse {
		cmds = append(cmds, m.s3Form.Init())
	}
	// 'ctty serial <name>' connects straight away instead of parking the
	// user on the device list they just typed a name to skip.
	if m.pendingSerial != nil {
		dev := *m.pendingSerial
		cmds = append(cmds, func() tea.Msg { return serialConnectMsg{device: dev} })
	}

	// 'ctty telnet <name|host>' connects straight away instead of parking
	// the user on the device list they just typed a target to skip.
	if m.pendingTelnet != nil {
		host := *m.pendingTelnet
		cmds = append(cmds, func() tea.Msg { return telnetConnectMsg{host: host} })
	}

	return tea.Batch(cmds...)
}

// Update handles model updates
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	// The Windows legacy console gets a one-column safety margin: every
	// size consumer in the UI (this model and all sub-forms, which only
	// ever receive the message through here) budgets against width-1, so
	// no frame ever writes into the last column. That column is where
	// ConHost's auto-return (see setupWindowsConsoleOutput) and any
	// width-reporting slack would otherwise push right borders off their
	// corners and scroll titles off the top.
	if sizeMsg, ok := msg.(tea.WindowSizeMsg); ok && isWindowsLegacyConsole() && sizeMsg.Width > 1 {
		sizeMsg.Width--
		msg = sizeMsg
	}

	// While the in-app serial assistant is on screen it owns the keyboard
	// and its own port; only its two exit messages go through the normal
	// dispatch below.
	if m.viewMode == ViewSerialMonitor && m.serialMonitor != nil {
		switch msg.(type) {
		case serialMonitorDoneMsg, serialMonitorSwitchMsg:
		default:
			if sizeMsg, ok := msg.(tea.WindowSizeMsg); ok {
				m.width = sizeMsg.Width
				m.height = sizeMsg.Height
				m.styles = NewStyles(m.width)
			}
			var monitorCmd tea.Cmd
			m.serialMonitor, monitorCmd = m.serialMonitor.Update(msg)
			return m, monitorCmd
		}
	}

	// While the in-app telnet assistant is on screen it owns the keyboard
	// and its own connection; only its two exit messages go through the
	// normal dispatch below.
	if m.viewMode == ViewTelnetMonitor && m.telnetMonitor != nil {
		switch msg.(type) {
		case telnetMonitorDoneMsg, telnetMonitorSwitchMsg:
		default:
			if sizeMsg, ok := msg.(tea.WindowSizeMsg); ok {
				m.width = sizeMsg.Width
				m.height = sizeMsg.Height
				m.styles = NewStyles(m.width)
			}
			var monitorCmd tea.Cmd
			m.telnetMonitor, monitorCmd = m.telnetMonitor.Update(msg)
			return m, monitorCmd
		}
	}

	// Handle different message types
	switch msg := msg.(type) {

	// Async self-update events MUST be routed to the update form regardless
	// of viewMode — the modal is on screen whenever these can fire.
	case updateProgressMsg, updateTickMsg, updateAppliedMsg, updateErrorMsg:
		if m.updateForm != nil {
			var newForm tea.Model
			newForm, cmd = m.updateForm.Update(msg)
			if uf, ok := newForm.(*updateFormModel); ok {
				m.updateForm = uf
			}
			return m, cmd
		}

	case tea.WindowSizeMsg:
		// Update terminal size and recalculate styles
		m.width = msg.Width
		m.height = msg.Height
		m.styles = NewStyles(m.width)
		m.ready = true

		// Update table height and columns based on new window size
		m.updateTableHeight()
		m.updateTableColumns()
		m.searchInput.Width = searchInputWidth(m.width, i18n.T("search.prompt"))

		// Update sub-forms if they exist
		if m.addForm != nil {
			m.addForm.width = m.width
			m.addForm.height = m.height
			m.addForm.styles = m.styles
		}
		if m.editForm != nil {
			m.editForm.width = m.width
			m.editForm.height = m.height
			m.editForm.styles = m.styles
		}
		if m.moveForm != nil {
			m.moveForm.width = m.width
			m.moveForm.height = m.height
			m.moveForm.styles = m.styles
		}
		if m.infoForm != nil {
			m.infoForm.width = m.width
			m.infoForm.height = m.height
			m.infoForm.styles = m.styles
		}
		if m.portForwardForm != nil {
			newForm, _ := m.portForwardForm.Update(msg)
			m.portForwardForm = newForm
		}
		if m.helpForm != nil {
			m.helpForm.width = m.width
			m.helpForm.height = m.height
			m.helpForm.styles = m.styles
		}
		if m.fileSelectorForm != nil {
			m.fileSelectorForm.width = m.width
			m.fileSelectorForm.height = m.height
			m.fileSelectorForm.styles = m.styles
		}
		if m.serialForm != nil {
			m.serialForm.Update(msg)
		}
		if m.telnetForm != nil {
			m.telnetForm.Update(msg)
		}
		if m.sftpForm != nil {
			m.sftpForm.Update(msg)
		}
		if m.ftpSitesForm != nil {
			m.ftpSitesForm.Update(msg)
		}
		if m.ftpForm != nil {
			m.ftpForm.Update(msg)
		}
		if m.webdavSitesForm != nil {
			m.webdavSitesForm.Update(msg)
		}
		if m.webdavForm != nil {
			m.webdavForm.Update(msg)
		}
		if m.s3SitesForm != nil {
			m.s3SitesForm.Update(msg)
		}
		if m.s3Form != nil {
			m.s3Form.Update(msg)
		}
		if m.localBrowserForm != nil {
			m.localBrowserForm.Update(msg)
		}
		if m.settingsForm != nil {
			newForm, _ := m.settingsForm.Update(msg)
			m.settingsForm = newForm
		}
		if m.snippetForm != nil {
			m.snippetForm.Update(msg)
		}
		if m.updateForm != nil {
			m.updateForm.Update(msg)
		}
		return m, nil

	case pingResultMsg:
		// Handle ping result - update table display
		if msg != nil {
			// Update the table to reflect the new ping status
			m.updateTableRows()
		}
		return m, nil

	case versionCheckMsg:
		// Handle version check result
		if msg != nil {
			m.updateInfo = msg
		}
		return m, nil

	case updateCloseMsg:
		m.updateForm = nil
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case versionErrorMsg:
		// Handle version check error (silently - not critical)
		// We don't want to show error messages for version checks
		// as it might disrupt the user experience
		return m, nil

	case errorMsg:
		// Handle general error messages
		if string(msg) == "clear" {
			m.showingError = false
			m.errorMessage = ""
		}
		return m, nil

	case addFormSubmitMsg:
		if msg.err != nil {
			// Show error in form
			if m.addForm != nil {
				m.addForm.err = msg.err.Error()
			}
			return m, nil
		} else {
			// Success: refresh hosts and return to list view
			var hosts []config.SSHHost
			var err error

			if m.configFile != "" {
				hosts, err = config.ParseSSHConfigFile(m.configFile)
			} else {
				hosts, err = config.ParseSSHConfig()
			}

			if err != nil {
				return m, tea.Quit
			}
			m.allHosts = hosts
			m.hosts = m.sortHosts(m.applyVisibilityFilter(hosts))

			// Reapply search filter if there is one active
			if m.searchInput.Value() != "" {
				m.filteredHosts = m.filterHosts(m.searchInput.Value())
			} else {
				m.filteredHosts = m.hosts
			}

			m.updateTableRows()
			m.viewMode = ViewList
			m.addForm = nil
			m.table.Focus()
			return m, nil
		}

	case addFormCancelMsg:
		// Cancel: return to list view
		m.viewMode = ViewList
		m.addForm = nil
		m.table.Focus()
		return m, nil

	case editFormSubmitMsg:
		if msg.err != nil {
			// Show error in form
			if m.editForm != nil {
				m.editForm.err = msg.err.Error()
			}
			return m, nil
		} else {
			// Success: refresh hosts and return to list view
			var hosts []config.SSHHost
			var err error

			if m.configFile != "" {
				hosts, err = config.ParseSSHConfigFile(m.configFile)
			} else {
				hosts, err = config.ParseSSHConfig()
			}

			if err != nil {
				return m, tea.Quit
			}
			m.allHosts = hosts
			m.hosts = m.sortHosts(m.applyVisibilityFilter(hosts))

			// Reapply search filter if there is one active
			if m.searchInput.Value() != "" {
				m.filteredHosts = m.filterHosts(m.searchInput.Value())
			} else {
				m.filteredHosts = m.hosts
			}

			m.updateTableRows()
			m.viewMode = ViewList
			m.editForm = nil
			m.table.Focus()
			return m, nil
		}

	case editFormCancelMsg:
		// Cancel: return to list view
		m.viewMode = ViewList
		m.editForm = nil
		m.table.Focus()
		return m, nil

	case moveFormSubmitMsg:
		if msg.err != nil {
			m.viewMode = ViewList
			m.moveForm = nil
			m.table.Focus()
			return m, m.flashError(msg.err)
		} else {
			// Success: refresh hosts and return to list view
			var hosts []config.SSHHost
			var err error

			if m.configFile != "" {
				hosts, err = config.ParseSSHConfigFile(m.configFile)
			} else {
				hosts, err = config.ParseSSHConfig()
			}

			if err != nil {
				return m, tea.Quit
			}
			m.allHosts = hosts
			m.hosts = m.sortHosts(m.applyVisibilityFilter(hosts))

			// Reapply search filter if there is one active
			if m.searchInput.Value() != "" {
				m.filteredHosts = m.filterHosts(m.searchInput.Value())
			} else {
				m.filteredHosts = m.hosts
			}

			m.updateTableRows()
			m.viewMode = ViewList
			m.moveForm = nil
			m.table.Focus()
			return m, nil
		}

	case moveFormCancelMsg:
		// Cancel: return to list view
		m.viewMode = ViewList
		m.moveForm = nil
		m.table.Focus()
		return m, nil

	case infoFormCancelMsg:
		// Cancel: return to list view
		m.viewMode = ViewList
		m.infoForm = nil
		m.table.Focus()
		return m, nil

	case fileSelectorMsg:
		if msg.cancelled {
			// Cancel: return to list view
			m.viewMode = ViewList
			m.fileSelectorForm = nil
			m.table.Focus()
			return m, nil
		}
		// File selected: proceed to add form with selected file
		initialName := m.searchInput.Value()
		m.addForm = NewAddForm(initialName, m.styles, m.width, m.height, msg.selectedFile)
		m.viewMode = ViewAdd
		m.fileSelectorForm = nil
		return m, m.addForm.Init()

	case infoFormEditMsg:
		// Switch from info to edit mode
		editForm, err := NewEditForm(msg.hostName, m.styles, m.width, m.height, m.configFile)
		if err != nil {
			m.viewMode = ViewList
			m.infoForm = nil
			m.table.Focus()
			return m, m.flashError(err)
		}
		m.editForm = editForm
		m.infoForm = nil
		m.viewMode = ViewEdit
		return m, m.editForm.Init()

	case portForwardSubmitMsg:
		if msg.err != nil {
			// Show error in form
			if m.portForwardForm != nil {
				m.portForwardForm.err = msg.err.Error()
			}
			return m, nil
		} else {
			// Success: execute SSH command with port forwarding
			if len(msg.sshArgs) > 0 {
				// Insert StrictHostKeyChecking at the beginning of sshArgs
				sshArgs := make([]string, 0, len(msg.sshArgs)+3)
				sshArgs = append(sshArgs, "-o", "StrictHostKeyChecking=accept-new")
				// msg.sshArgs ends with the destination host; '--' keeps a
				// legacy/imported leading-dash alias from being parsed as an
				// ssh option.
				sshArgs = append(sshArgs, msg.sshArgs[:len(msg.sshArgs)-1]...)
				sshArgs = append(sshArgs, "--", msg.sshArgs[len(msg.sshArgs)-1])
				sshCmd := exec.Command("ssh", sshArgs...)

				// Inject SSH_ASKPASS env so saved passwords work like direct connect.
				hostName := ""
				if m.portForwardForm != nil {
					hostName = m.portForwardForm.hostName
				}
				if hostName == "" && len(msg.sshArgs) > 0 {
					hostName = msg.sshArgs[len(msg.sshArgs)-1]
				}
				if hostName != "" {
					configureSSHAskpass(sshCmd, hostName)
				}

				// Record the connection in history
				if m.historyManager != nil && m.portForwardForm != nil {
					err := m.historyManager.RecordConnection(m.portForwardForm.hostName)
					if err != nil {
						fmt.Fprintf(os.Stderr, "Warning: Could not record connection history: %v\n", err)
					}
				}

				return m, execProcess(sshCmd, func(err error) tea.Msg {
					return tea.Quit()
				})
			}

			// If no SSH args, just return to list view
			m.viewMode = ViewList
			m.portForwardForm = nil
			m.table.Focus()
			return m, nil
		}

	case portForwardCancelMsg:
		// Cancel: return to list view
		m.viewMode = ViewList
		m.portForwardForm = nil
		m.table.Focus()
		return m, nil

	case helpCloseMsg:
		targetView := m.helpPrevView
		if targetView == 0 {
			targetView = ViewList
		}
		m.viewMode = targetView
		m.helpForm = nil
		if targetView == ViewList {
			m.table.Focus()
		}
		return m, nil

	case s3ShowHelpMsg:
		m.helpPrevView = m.viewMode
		m.helpForm = NewHelpForm(m.styles, m.width, m.height, m.currentVersion)
		m.viewMode = ViewHelp
		return m, nil

	case serialConnectMsg:
		m.serialForm = nil
		// How this connection opens is a setting, not a hard-coded split:
		// the CLI flag wins, then the device's own mode, then the global
		// start mode, and only then the built-in default (the assistant
		// monitor — 'ctty serial' and the TUI resolve the same way).
		if m.serialConnectMode(msg.device) == serialconfig.ModeRaw {
			return m, execInTerminal(serialconfig.NewExecCommand(msg.device), func(err error) tea.Msg {
				return serialConnectDoneMsg{err: err}
			})
		}
		monitor := newSerialMonitor(m.styles, m.width, m.height, msg.device)
		m.serialMonitor = monitor
		m.viewMode = ViewSerialMonitor
		// Mouse reporting is a serial-console affordance (wheel = scroll the
		// receive pane). It is switched on for this page only, so every other
		// view keeps the terminal's native drag-select.
		return m, tea.Batch(monitor.Init(), monitorMouseCmd(true))

	case serialMonitorDoneMsg:
		mouseCmd := tea.Cmd(nil)
		if m.serialMonitor != nil {
			m.serialMonitor.closePort()
			m.serialMonitor = nil
			mouseCmd = monitorMouseCmd(false)
		}
		// 'ctty serial' launched straight into the assistant: Esc means
		// quit the program, not fall back to a device list the user never
		// opened. Keep this in sync with serialConnectDoneMsg so the port
		// is always closed before the process exits.
		if m.serialOnly {
			return m, tea.Quit
		}
		m.viewMode = ViewSerial
		m.serialForm = NewSerialForm(m.styles, m.width, m.height)
		if msg.err != nil {
			m.serialForm.setStatus("Serial: " + msg.err.Error())
		} else {
			m.serialForm.setStatus(i18n.T("serial.monitor.disconnected"))
		}
		return m, mouseCmd

	case serialMonitorSwitchMsg:
		if m.serialMonitor == nil {
			m.viewMode = ViewSerial
			m.serialForm = NewSerialForm(m.styles, m.width, m.height)
			return m, nil
		}
		dev := m.serialMonitor.dev
		m.serialMonitor.closePort()
		m.serialMonitor = nil
		m.viewMode = ViewList
		m.table.Focus()
		return m, execInTerminal(serialconfig.NewExecCommand(dev), func(err error) tea.Msg {
			return serialConnectDoneMsg{err: err}
		})

	case switchProtocolMsg:
		if m.serialOnly || m.telnetOnly || m.ftpOnly || m.webdavOnly || m.s3Only {
			return m, nil
		}
		// Clean up any active sub-forms or connections
		if m.viewMode == ViewFTPBrowse && m.ftpForm != nil && m.ftpForm.client != nil {
			_ = m.ftpForm.client.Close()
		}
		if m.viewMode == ViewWebDAVBrowse && m.webdavForm != nil && m.webdavForm.client != nil {
			_ = m.webdavForm.client.Close()
		}
		if m.viewMode == ViewS3Browse && m.s3Form != nil && m.s3Form.client != nil {
			_ = m.s3Form.client.Close()
		}
		if m.viewMode == ViewSFTP && m.sftpForm != nil {
			m.sftpForm.cancelConnect()
		}
		if m.viewMode == ViewSFTP && m.sftpForm != nil && m.sftpForm.client != nil {
			_ = m.sftpForm.client.Close()
		}
		if m.serialMonitor != nil {
			m.serialMonitor.closePort()
			m.serialMonitor = nil
		}
		if m.telnetMonitor != nil {
			m.telnetMonitor.closePort()
			m.telnetMonitor = nil
		}
		m.serialForm = nil
		m.telnetForm = nil
		m.ftpSitesForm = nil
		m.ftpForm = nil
		m.webdavSitesForm = nil
		m.webdavForm = nil
		m.s3SitesForm = nil
		m.s3Form = nil
		m.localBrowserForm = nil

		switch msg.target {
		case ViewSerial:
			m.serialForm = NewSerialForm(m.styles, m.width, m.height)
			m.viewMode = ViewSerial
			return m, nil
		case ViewTelnet:
			m.telnetForm = NewTelnetForm(m.styles, m.width, m.height)
			m.viewMode = ViewTelnet
			return m, nil
		case ViewFTP:
			m.ftpSitesForm = NewFTPSitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewFTP
			return m, nil
		case ViewWebDAV:
			m.webdavSitesForm = NewWebDAVSitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewWebDAV
			return m, nil
		case ViewS3:
			m.s3SitesForm = NewS3SitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewS3
			return m, nil
		case ViewLocalBrowser:
			cwd, err := os.Getwd()
			if err != nil {
				cwd = ""
			}
			m.localBrowserForm = NewLocalBrowserForm(m.styles, m.width, m.height, cwd)
			m.viewMode = ViewLocalBrowser
			return m, nil
		default: // ViewList
			m.viewMode = ViewList
			m.table.Focus()
			return m, nil
		}

	case reloadConfigMsg:
		if err := m.reloadHosts(); err == nil {
			m.setStatus(i18n.T("main.config_reloaded"))
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case serialDoneMsg:
		if m.serialMonitor != nil {
			m.serialMonitor.closePort()
			m.serialMonitor = nil
		}
		m.serialForm = nil
		if m.serialOnly {
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case serialConnectDoneMsg:
		if m.serialMonitor != nil {
			m.serialMonitor.closePort()
			m.serialMonitor = nil
		}
		m.serialForm = nil
		if m.serialOnly {
			return m, tea.Quit
		}
		m.viewMode = ViewSerial
		m.serialForm = NewSerialForm(m.styles, m.width, m.height)
		if msg.err != nil {
			m.serialForm.setStatus("Serial: " + msg.err.Error())
		} else {
			m.serialForm.setStatus("Disconnected.")
		}
		return m, nil

	case telnetConnectMsg:
		// How this connection opens is a setting, not a hard-coded split:
		// the CLI flag wins, then the host's own mode, then the global
		// start mode, and only then the built-in default (the assistant
		// monitor — 'ctty telnet' and the TUI resolve the same way).
		m.telnetForm = nil
		if m.telnetConnectMode(msg.host) == telnetconfig.ModeRaw {
			// Suspend the TUI and run the interactive telnet bridge; the
			// terminal is released to normal (raw) mode for the session.
			return m, execInTerminal(telnetclient.NewExecCommand(msg.host), func(err error) tea.Msg {
				return telnetMonitorDoneMsg{err: err}
			})
		}
		monitor := newTelnetMonitor(m.styles, m.width, m.height, msg.host)
		m.telnetMonitor = monitor
		m.viewMode = ViewTelnetMonitor
		// Mouse reporting is a console affordance (wheel = scroll the
		// receive pane). It is switched on for this page only, so every other
		// view keeps the terminal's native drag-select.
		return m, tea.Batch(monitor.Init(), monitorMouseCmd(true))

	case telnetMonitorDoneMsg:
		mouseCmd := tea.Cmd(nil)
		if m.telnetMonitor != nil {
			m.telnetMonitor.closePort()
			m.telnetMonitor = nil
			mouseCmd = monitorMouseCmd(false)
		}
		// 'ctty telnet' launched straight into the assistant: Esc means
		// quit the program, not fall back to a host list the user never
		// opened. Keep this in sync with the raw bridge path so the
		// connection is always closed before the process exits.
		if m.telnetOnly {
			return m, tea.Batch(mouseCmd, tea.Quit)
		}
		m.viewMode = ViewTelnet
		m.telnetForm = NewTelnetForm(m.styles, m.width, m.height)
		if msg.err != nil {
			m.telnetForm.setStatus("Telnet: " + msg.err.Error())
		} else {
			m.telnetForm.setStatus(i18n.T("telnet.monitor.disconnected"))
		}
		return m, mouseCmd

	case telnetMonitorSwitchMsg:
		if m.telnetMonitor == nil {
			m.viewMode = ViewTelnet
			m.telnetForm = NewTelnetForm(m.styles, m.width, m.height)
			return m, nil
		}
		host := m.telnetMonitor.dev
		m.telnetMonitor.closePort()
		m.telnetMonitor = nil
		m.viewMode = ViewList
		m.table.Focus()
		return m, tea.Batch(monitorMouseCmd(false), execInTerminal(telnetclient.NewExecCommand(host), func(err error) tea.Msg {
			return telnetMonitorDoneMsg{err: err}
		}))

	case telnetDoneMsg:
		if m.telnetMonitor != nil {
			m.telnetMonitor.closePort()
			m.telnetMonitor = nil
		}
		m.telnetForm = nil
		if m.telnetOnly {
			// Launched via 'ctty telnet' — exit entirely
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case sftpDoneMsg:
		if m.sftpForm != nil {
			m.sftpForm.cancelConnect()
		}
		if m.sftpForm != nil && m.sftpForm.client != nil {
			_ = m.sftpForm.client.Close()
		}
		m.sftpForm = nil
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case ftpOpenBrowserMsg:
		m.ftpSitesForm = nil
		layout := config.FTPLayoutDual
		if m.appConfig != nil {
			layout = config.NormalizeFTPLayout(m.appConfig.FTPLayout)
		}
		m.ftpForm = NewFTPFormWithLayout(m.styles, m.width, m.height, msg.siteName, layout)
		m.viewMode = ViewFTPBrowse
		m.ftpFromSites = true
		return m, m.ftpForm.Init()

	case ftpDoneMsg:
		if m.ftpForm != nil && m.ftpForm.client != nil {
			_ = m.ftpForm.client.Close()
		}
		m.ftpForm = nil
		if m.viewMode == ViewFTPBrowse && m.ftpFromSites {
			m.ftpFromSites = false
			m.ftpSitesForm = NewFTPSitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewFTP
			return m, nil
		}
		m.ftpSitesForm = nil
		m.ftpFromSites = false
		if m.ftpOnly {
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case webdavOpenBrowserMsg:
		m.webdavSitesForm = nil
		layout := config.WebDAVLayoutDual
		if m.appConfig != nil {
			layout = config.NormalizeWebDAVLayout(m.appConfig.WebDAVLayout)
		}
		m.webdavForm = NewWebDAVFormWithLayout(m.styles, m.width, m.height, msg.siteName, layout)
		m.viewMode = ViewWebDAVBrowse
		m.webdavFromSites = true
		return m, m.webdavForm.Init()

	case webdavDoneMsg:
		if m.webdavForm != nil && m.webdavForm.client != nil {
			_ = m.webdavForm.client.Close()
		}
		m.webdavForm = nil
		if m.viewMode == ViewWebDAVBrowse && m.webdavFromSites {
			m.webdavFromSites = false
			m.webdavSitesForm = NewWebDAVSitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewWebDAV
			return m, nil
		}
		m.webdavSitesForm = nil
		m.webdavFromSites = false
		if m.webdavOnly {
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case webdavSitesDoneMsg:
		m.webdavSitesForm = nil
		if m.webdavOnly {
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case s3OpenBrowserMsg:
		m.s3SitesForm = nil
		layout := config.S3LayoutDual
		if m.appConfig != nil {
			layout = config.NormalizeS3Layout(m.appConfig.S3Layout)
		}
		m.s3Form = NewS3FormWithLayout(m.styles, m.width, m.height, msg.siteName, layout)
		m.viewMode = ViewS3Browse
		m.s3FromSites = true
		return m, m.s3Form.Init()

	case s3DoneMsg:
		if m.s3Form != nil && m.s3Form.client != nil {
			_ = m.s3Form.client.Close()
		}
		m.s3Form = nil
		if m.viewMode == ViewS3Browse && m.s3FromSites {
			m.s3FromSites = false
			m.s3SitesForm = NewS3SitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewS3
			return m, nil
		}
		m.s3SitesForm = nil
		m.s3FromSites = false
		if m.s3Only {
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case s3SitesDoneMsg:
		m.s3SitesForm = nil
		if m.s3Only {
			return m, tea.Quit
		}
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case localDoneMsg:
		m.localBrowserForm = nil
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case settingsCloseMsg:
		m.settingsForm = nil
		m.viewMode = ViewList
		m.table.Focus()
		if msg.Saved && msg.AppConfig != nil {
			m.appConfig = msg.AppConfig
			if m.appConfig.Theme != "" {
				th := theme.GetTheme(m.appConfig.Theme)
				m.styles = ApplyTheme(th)
				m.updateTableStyles()
			}
			m.searchInput.Placeholder = i18n.T("search.placeholder")
			m.updateTableRows()
			m.setStatus(i18n.T("settings.saved_toast"))
		} else {
			if m.appConfig != nil && m.appConfig.Theme != "" {
				th := theme.GetTheme(m.appConfig.Theme)
				m.styles = ApplyTheme(th)
				m.updateTableStyles()
			}
		}
		return m, nil

	case snippetCloseMsg:
		m.snippetForm = nil
		m.viewMode = ViewList
		m.table.Focus()
		return m, nil

	case hostStatsResultMsg:
		if m.peekOpen && m.peekHost != nil && m.peekHost.Name == msg.hostName {
			m.peekLoading = false
			if msg.err != nil {
				m.peekErr = msg.errorText()
				m.peekStats = nil
			} else {
				m.peekStats = msg.stats
				m.peekErr = ""
			}
		}
		return m, nil

	case batchExecDoneMsg:
		m.batchRunning = false
		m.batchResults = msg.results
		m.batchScroll = 0
		return m, nil

	case snippetSubmitMsg:
		m.snippetForm = nil
		m.viewMode = ViewList
		m.table.Focus()
		if len(msg.hostNames) > 1 {
			m.batchResultOpen = true
			m.batchRunning = true
			m.batchCommand = msg.command
			m.batchHostCount = len(msg.hostNames)
			m.batchResults = nil
			m.batchScroll = 0
			hostMap := make(map[string]config.SSHHost)
			for _, h := range m.allHosts {
				hostMap[h.Name] = h
			}
			var targets []config.SSHHost
			for _, name := range msg.hostNames {
				if h, ok := hostMap[name]; ok {
					targets = append(targets, h)
				} else {
					targets = append(targets, config.SSHHost{Name: name, Hostname: name})
				}
			}
			return m, batchExecCmd(targets, m.configFile, msg.command)
		}
		// Execute the command via ssh and suspend TUI
		var sshCmd *exec.Cmd
		if m.configFile != "" {
			sshCmd = exec.Command("ssh", "-F", m.configFile, "-o", "StrictHostKeyChecking=accept-new", "--", msg.hostName, msg.command)
		} else {
			sshCmd = exec.Command("ssh", "-o", "StrictHostKeyChecking=accept-new", "--", msg.hostName, msg.command)
		}
		configureSSHAskpass(sshCmd, msg.hostName)
		return m, execProcess(sshCmd, func(err error) tea.Msg {
			return tea.Quit()
		})

	case tea.KeyMsg:
		// Handle view-specific key presses
		switch m.viewMode {
		case ViewAdd:
			if m.addForm != nil {
				var newForm *addFormModel
				newForm, cmd = m.addForm.Update(msg)
				m.addForm = newForm
				return m, cmd
			}
		case ViewEdit:
			if m.editForm != nil {
				var updatedModel tea.Model
				updatedModel, cmd = m.editForm.Update(msg)
				m.editForm = updatedModel.(*editFormModel)
				return m, cmd
			}
		case ViewMove:
			if m.moveForm != nil {
				var newForm *moveFormModel
				newForm, cmd = m.moveForm.Update(msg)
				m.moveForm = newForm
				return m, cmd
			}
		case ViewInfo:
			if m.infoForm != nil {
				var newForm *infoFormModel
				newForm, cmd = m.infoForm.Update(msg)
				m.infoForm = newForm
				return m, cmd
			}
		case ViewPortForward:
			if m.portForwardForm != nil {
				var newForm *portForwardModel
				newForm, cmd = m.portForwardForm.Update(msg)
				m.portForwardForm = newForm
				return m, cmd
			}
		case ViewHelp:
			if m.helpForm != nil {
				var newForm *helpModel
				newForm, cmd = m.helpForm.Update(msg)
				m.helpForm = newForm
				return m, cmd
			}
		case ViewFileSelector:
			if m.fileSelectorForm != nil {
				var newForm *fileSelectorModel
				newForm, cmd = m.fileSelectorForm.Update(msg)
				m.fileSelectorForm = newForm
				return m, cmd
			}
		case ViewSerial:
			if m.serialForm != nil {
				updatedModel, cmd := m.serialForm.Update(msg)
				if sm, ok := updatedModel.(*serialFormModel); ok {
					m.serialForm = sm
				}
				return m, cmd
			}
		case ViewTelnet:
			if m.telnetForm != nil {
				updatedModel, cmd := m.telnetForm.Update(msg)
				if tm, ok := updatedModel.(*telnetFormModel); ok {
					m.telnetForm = tm
				}
				return m, cmd
			}
		case ViewSFTP:
			if m.sftpForm != nil {
				updatedModel, cmd := m.sftpForm.Update(msg)
				if sm, ok := updatedModel.(*sftpFormModel); ok {
					m.sftpForm = sm
				}
				return m, cmd
			}
		case ViewFTP:
			if m.ftpSitesForm != nil {
				updatedModel, cmd := m.ftpSitesForm.Update(msg)
				if fm, ok := updatedModel.(*ftpSitesModel); ok {
					m.ftpSitesForm = fm
				}
				return m, cmd
			}
		case ViewFTPBrowse:
			if m.ftpForm != nil {
				updatedModel, cmd := m.ftpForm.Update(msg)
				if fm, ok := updatedModel.(*ftpFormModel); ok {
					m.ftpForm = fm
				}
				return m, cmd
			}
		case ViewWebDAV:
			if m.webdavSitesForm != nil {
				updatedModel, cmd := m.webdavSitesForm.Update(msg)
				if fm, ok := updatedModel.(*webdavSitesModel); ok {
					m.webdavSitesForm = fm
				}
				return m, cmd
			}
		case ViewWebDAVBrowse:
			if m.webdavForm != nil {
				updatedModel, cmd := m.webdavForm.Update(msg)
				if fm, ok := updatedModel.(*webdavFormModel); ok {
					m.webdavForm = fm
				}
				return m, cmd
			}
		case ViewS3:
			if m.s3SitesForm != nil {
				updatedModel, cmd := m.s3SitesForm.Update(msg)
				if fm, ok := updatedModel.(*s3SitesModel); ok {
					m.s3SitesForm = fm
				}
				return m, cmd
			}
		case ViewS3Browse:
			if m.s3Form != nil {
				updatedModel, cmd := m.s3Form.Update(msg)
				if fm, ok := updatedModel.(*s3FormModel); ok {
					m.s3Form = fm
				}
				return m, cmd
			}
		case ViewLocalBrowser:
			if m.localBrowserForm != nil {
				updatedModel, cmd := m.localBrowserForm.Update(msg)
				if fm, ok := updatedModel.(*localBrowserModel); ok {
					m.localBrowserForm = fm
				}
				return m, cmd
			}
		case ViewSettings:
			if m.settingsForm != nil {
				var newForm *settingsFormModel
				newForm, cmd = m.settingsForm.Update(msg)
				m.settingsForm = newForm
				return m, cmd
			}
		case ViewSnippet:
			if m.snippetForm != nil {
				updatedModel, cmd := m.snippetForm.Update(msg)
				if sm, ok := updatedModel.(*snippetFormModel); ok {
					m.snippetForm = sm
				}
				return m, cmd
			}
		case ViewUpdate:
			if m.updateForm != nil {
				var newForm tea.Model
				newForm, cmd = m.updateForm.Update(msg)
				if uf, ok := newForm.(*updateFormModel); ok {
					m.updateForm = uf
				}
				return m, cmd
			}
		case ViewList:
			// Handle list view keys
			return m.handleListViewKeys(msg)
		}
	}

	// Forward messages to the active view mode (for cursor blink, submodel async events, etc.)
	switch m.viewMode {
	case ViewPortForward:
		if m.portForwardForm != nil {
			newForm, pfCmd := m.portForwardForm.Update(msg)
			m.portForwardForm = newForm
			return m, pfCmd
		}
	case ViewEdit:
		if m.editForm != nil {
			updatedModel, editCmd := m.editForm.Update(msg)
			if em, ok := updatedModel.(*editFormModel); ok {
				m.editForm = em
			}
			return m, editCmd
		}
	case ViewAdd:
		if m.addForm != nil {
			newForm, addCmd := m.addForm.Update(msg)
			m.addForm = newForm
			return m, addCmd
		}
	case ViewSerial:
		if m.serialForm != nil {
			updatedModel, serialCmd := m.serialForm.Update(msg)
			if sm, ok := updatedModel.(*serialFormModel); ok {
				m.serialForm = sm
			}
			return m, serialCmd
		}
	case ViewSettings:
		if m.settingsForm != nil {
			newForm, setCmd := m.settingsForm.Update(msg)
			m.settingsForm = newForm
			return m, setCmd
		}
	case ViewSFTP:
		if m.sftpForm != nil {
			updatedModel, sftpCmd := m.sftpForm.Update(msg)
			if sm, ok := updatedModel.(*sftpFormModel); ok {
				m.sftpForm = sm
			}
			return m, sftpCmd
		}
	case ViewTelnet:
		if m.telnetForm != nil {
			updatedModel, telnetCmd := m.telnetForm.Update(msg)
			if tm, ok := updatedModel.(*telnetFormModel); ok {
				m.telnetForm = tm
			}
			return m, telnetCmd
		}
	case ViewFTP:
		if m.ftpSitesForm != nil {
			updatedModel, ftpCmd := m.ftpSitesForm.Update(msg)
			if fm, ok := updatedModel.(*ftpSitesModel); ok {
				m.ftpSitesForm = fm
			}
			return m, ftpCmd
		}
	case ViewFTPBrowse:
		if m.ftpForm != nil {
			updatedModel, ftpCmd := m.ftpForm.Update(msg)
			if fm, ok := updatedModel.(*ftpFormModel); ok {
				m.ftpForm = fm
			}
			return m, ftpCmd
		}
	case ViewWebDAV:
		if m.webdavSitesForm != nil {
			updatedModel, webdavCmd := m.webdavSitesForm.Update(msg)
			if wm, ok := updatedModel.(*webdavSitesModel); ok {
				m.webdavSitesForm = wm
			}
			return m, webdavCmd
		}
	case ViewWebDAVBrowse:
		if m.webdavForm != nil {
			updatedModel, webdavCmd := m.webdavForm.Update(msg)
			if wm, ok := updatedModel.(*webdavFormModel); ok {
				m.webdavForm = wm
			}
			return m, webdavCmd
		}
	case ViewS3:
		if m.s3SitesForm != nil {
			updatedModel, s3Cmd := m.s3SitesForm.Update(msg)
			if sm, ok := updatedModel.(*s3SitesModel); ok {
				m.s3SitesForm = sm
			}
			return m, s3Cmd
		}
	case ViewS3Browse:
		if m.s3Form != nil {
			updatedModel, s3Cmd := m.s3Form.Update(msg)
			if sm, ok := updatedModel.(*s3FormModel); ok {
				m.s3Form = sm
			}
			return m, s3Cmd
		}
	case ViewLocalBrowser:
		if m.localBrowserForm != nil {
			updatedModel, lbCmd := m.localBrowserForm.Update(msg)
			if lm, ok := updatedModel.(*localBrowserModel); ok {
				m.localBrowserForm = lm
			}
			return m, lbCmd
		}
	case ViewSnippet:
		if m.snippetForm != nil {
			updatedModel, snipCmd := m.snippetForm.Update(msg)
			if sm, ok := updatedModel.(*snippetFormModel); ok {
				m.snippetForm = sm
			}
			return m, snipCmd
		}
	}

	return m, cmd
}

func (m Model) handleListViewKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	key := msg.String()

	if m.tagPickerOpen {
		tagItems := m.getTagCounts()
		switch key {
		case "esc", "q":
			m.tagPickerOpen = false
			return m, nil
		case "up", "k":
			if m.tagPickerCursor > 0 {
				m.tagPickerCursor--
			}
			return m, nil
		case "down", "j":
			if m.tagPickerCursor < len(tagItems) {
				m.tagPickerCursor++
			}
			return m, nil
		case "c":
			m.selectedTag = ""
			m.tagPickerOpen = false
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.table.SetCursor(0)
			m.updateTableRows()
			m.setStatus(i18n.T("tags.cleared"))
			return m, nil
		case "enter":
			if m.tagPickerCursor == 0 {
				m.selectedTag = ""
			} else if m.tagPickerCursor-1 < len(tagItems) {
				m.selectedTag = tagItems[m.tagPickerCursor-1].tag
			}
			m.tagPickerOpen = false
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.table.SetCursor(0)
			m.updateTableRows()
			return m, nil
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			idx := int(key[0] - '1')
			if idx < len(tagItems) {
				m.selectedTag = tagItems[idx].tag
				m.tagPickerOpen = false
				m.filteredHosts = m.filterHosts(m.searchInput.Value())
				m.table.SetCursor(0)
				m.updateTableRows()
				return m, nil
			}
		}
		return m, nil
	}

	if m.peekOpen {
		switch key {
		case "esc", "q", "v":
			m.peekOpen = false
			m.peekHost = nil
			m.peekLoading = false
			m.peekStats = nil
			m.peekErr = ""
			return m, nil
		case "r":
			if m.peekHost != nil {
				m.peekLoading = true
				m.peekErr = ""
				return m, fetchHostStatsCmd(*m.peekHost, m.configFile)
			}
			return m, nil
		case "y":
			if m.peekHost != nil {
				cmdStr := FormatSSHCommand(*m.peekHost, m.configFile)
				copyToClipboard(cmdStr)
				m.setStatus(fmt.Sprintf(i18n.T("main.copied"), cmdStr))
			}
			return m, nil
		case "enter":
			if m.peekHost != nil {
				targetHost := *m.peekHost
				m.peekOpen = false
				m.peekHost = nil
				var sshCmd *exec.Cmd
				if m.configFile != "" {
					sshCmd = exec.Command("ssh", "-F", m.configFile, "-o", "StrictHostKeyChecking=accept-new", "--", targetHost.Name)
				} else {
					sshCmd = exec.Command("ssh", "-o", "StrictHostKeyChecking=accept-new", "--", targetHost.Name)
				}
				configureSSHAskpass(sshCmd, targetHost.Name)
				return m, execProcess(sshCmd, func(err error) tea.Msg {
					return tea.Quit()
				})
			}
			return m, nil
		}
		return m, nil
	}

	if m.batchResultOpen {
		switch key {
		case "esc", "q":
			m.batchResultOpen = false
			m.batchRunning = false
			m.batchResults = nil
			return m, nil
		case "up", "k":
			if m.batchScroll > 0 {
				m.batchScroll--
			}
			return m, nil
		case "down", "j":
			m.batchScroll++
			return m, nil
		case "pgup":
			if m.batchScroll > 5 {
				m.batchScroll -= 5
			} else {
				m.batchScroll = 0
			}
			return m, nil
		case "pgdown":
			m.batchScroll += 5
			return m, nil
		}
		return m, nil
	}

	switch key {
	case "esc", "ctrl+c":
		if len(m.selectedHosts) > 0 {
			m.clearSelection()
			m.updateTableRows()
			m.setStatus(i18n.T("main.selection_cleared"))
			return m, nil
		}
		if m.deleteMode {
			// Exit delete mode
			m.deleteMode = false
			m.deleteHost = nil
			m.table.Focus()
			return m, nil
		}
		if m.searchMode {
			// Exit search mode back to table
			m.searchMode = false
			m.updateTableStyles()
			m.searchInput.Blur()
			m.table.Focus()
			return m, nil
		}
		// Use configurable key bindings for quit
		if m.appConfig != nil && m.appConfig.KeyBindings.ShouldQuitOnKey(key) {
			return m, tea.Quit
		}
	case "q":
		if !m.searchMode && !m.deleteMode {
			// Use configurable key bindings for quit
			if m.appConfig != nil && m.appConfig.KeyBindings.ShouldQuitOnKey(key) {
				return m, tea.Quit
			}
		}
	case " ":
		if !m.searchMode && !m.deleteMode {
			hostsToShow := m.filteredHosts
			if hostsToShow == nil {
				hostsToShow = m.hosts
			}
			cursor := m.table.Cursor()
			if cursor >= 0 && cursor < len(hostsToShow) {
				m.toggleHostSelected(hostsToShow[cursor].Name)
				if cursor < len(hostsToShow)-1 {
					m.table.SetCursor(cursor + 1)
				}
				m.updateTableRows()
				return m, nil
			}
		}
	case "ctrl+a":
		if !m.searchMode && !m.deleteMode {
			m.toggleSelectAllVisible()
			m.updateTableRows()
			return m, nil
		}
	case "v", "P":
		if !m.searchMode && !m.deleteMode {
			hostsToShow := m.filteredHosts
			if hostsToShow == nil {
				hostsToShow = m.hosts
			}
			cursor := m.table.Cursor()
			if cursor >= 0 && cursor < len(hostsToShow) {
				target := hostsToShow[cursor]
				m.peekOpen = true
				m.peekHost = &target
				m.peekLoading = true
				m.peekStats = nil
				m.peekErr = ""
				return m, fetchHostStatsCmd(target, m.configFile)
			}
		}
	case "/", "ctrl+f":
		if !m.searchMode && !m.deleteMode {
			// Enter search mode
			m.searchMode = true
			m.updateTableStyles()
			m.table.Blur()
			m.searchInput.Focus()
			// Don't trigger filtering when entering search mode - wait for user input
			return m, textinput.Blink
		}
	case "tab":
		if !m.deleteMode {
			// Switch focus between search input and table
			if m.searchMode {
				// Switch from search to table
				m.searchMode = false
				m.updateTableStyles()
				m.searchInput.Blur()
				m.table.Focus()
			} else {
				// Switch from table to search
				m.searchMode = true
				m.updateTableStyles()
				m.table.Blur()
				m.searchInput.Focus()
				// Don't trigger filtering when switching to search mode
				return m, textinput.Blink
			}
			return m, nil
		}
	case "enter":
		if m.searchMode {
			// Validate search and return to table mode to allow commands
			m.searchMode = false
			m.updateTableStyles()
			m.searchInput.Blur()
			m.table.Focus()
			return m, nil
		} else if m.deleteMode {
			return m.confirmDeleteHost()
		} else {
			// Connect to the selected host
			selected := m.table.SelectedRow()
			if len(selected) > 0 {
				hostName := extractHostNameFromTableRow(selected[0]) // Extract hostname from first column

				// Record the connection in history
				if m.historyManager != nil {
					err := m.historyManager.RecordConnection(hostName)
					if err != nil {
						// Log the error but don't prevent the connection
						fmt.Fprintf(os.Stderr, "Warning: Could not record connection history: %v\n", err)
					}
				}

				// Build the SSH command with the appropriate config file
				var sshCmd *exec.Cmd
				if m.configFile != "" {
					sshCmd = exec.Command("ssh", "-F", m.configFile, "-o", "StrictHostKeyChecking=accept-new", "--", hostName)
				} else {
					sshCmd = exec.Command("ssh", "-o", "StrictHostKeyChecking=accept-new", "--", hostName)
				}

				// Set up SSH_ASKPASS (and BatchMode relaxation) for zero-touch auto-login with saved passwords
				configureSSHAskpass(sshCmd, hostName)

				return m, execProcess(sshCmd, func(err error) tea.Msg {
					return tea.Quit()
				})
			}
		}
	case "y", "Y":
		if m.deleteMode {
			return m.confirmDeleteHost()
		}
		if !m.searchMode {
			if len(m.selectedHosts) > 0 {
				var cmds []string
				for _, h := range m.getSelectedHosts() {
					cmds = append(cmds, FormatSSHCommand(h, m.configFile))
				}
				joined := strings.Join(cmds, "\n")
				copyToClipboard(joined)
				m.setStatus(fmt.Sprintf(i18n.T("main.copied"), fmt.Sprintf("%d hosts", len(cmds))))
				return m, nil
			}
			cursor := m.table.Cursor()
			hostsToShow := m.filteredHosts
			if hostsToShow == nil {
				hostsToShow = m.hosts
			}
			if cursor >= 0 && cursor < len(hostsToShow) {
				cmdStr := FormatSSHCommand(hostsToShow[cursor], m.configFile)
				copyToClipboard(cmdStr)
				m.setStatus(fmt.Sprintf(i18n.T("main.copied"), cmdStr))
				return m, nil
			}
		}
	case "w":
		if !m.searchMode && !m.deleteMode {
			tagItems := m.getTagCounts()
			if len(tagItems) == 0 {
				m.setStatus(i18n.T("tags.none"))
				return m, nil
			}
			m.tagPickerOpen = true
			m.tagPickerCursor = 0
			for i, it := range tagItems {
				if it.tag == m.selectedTag {
					m.tagPickerCursor = i + 1
					break
				}
			}
			return m, nil
		}
	case "c":
		if !m.searchMode && !m.deleteMode {
			if m.selectedTag != "" {
				m.selectedTag = ""
				m.filteredHosts = m.filterHosts(m.searchInput.Value())
				m.table.SetCursor(0)
				m.updateTableRows()
				m.setStatus(i18n.T("tags.cleared"))
				return m, nil
			}
		}
	case "e":
		if !m.searchMode && !m.deleteMode {
			// Edit the selected host
			selected := m.table.SelectedRow()
			if len(selected) > 0 {
				hostName := extractHostNameFromTableRow(selected[0]) // Extract hostname from first column
				editForm, err := NewEditForm(hostName, m.styles, m.width, m.height, m.configFile)
				if err != nil {
					return m, m.flashError(err)
				}
				m.editForm = editForm
				m.viewMode = ViewEdit
				return m, m.editForm.Init()
			}
		}
	case "m":
		if !m.searchMode && !m.deleteMode {
			// Move the selected host to another config file
			selected := m.table.SelectedRow()
			if len(selected) > 0 {
				hostName := extractHostNameFromTableRow(selected[0]) // Extract hostname from first column
				moveForm, err := NewMoveForm(hostName, m.styles, m.width, m.height, m.configFile)
				if err != nil {
					// Show error message to user
					m.errorMessage = err.Error()
					m.showingError = true
					return m, func() tea.Msg {
						time.Sleep(3 * time.Second) // Show error for 3 seconds
						return errorMsg("clear")
					}
				}
				m.moveForm = moveForm
				m.viewMode = ViewMove
				return m, textinput.Blink
			}
		}
	case "i":
		if !m.searchMode && !m.deleteMode {
			// Show info for the selected host
			selected := m.table.SelectedRow()
			if len(selected) > 0 {
				hostName := extractHostNameFromTableRow(selected[0]) // Extract hostname from first column
				infoForm, err := NewInfoForm(hostName, m.styles, m.width, m.height, m.configFile)
				if err != nil {
					return m, m.flashError(err)
				}
				m.infoForm = infoForm
				m.viewMode = ViewInfo
				return m, nil
			}
		}
	case "a":
		if !m.searchMode && !m.deleteMode {
			initialName := m.searchInput.Value()
			// Check if there are multiple config files starting from the current base config
			var configFiles []string
			var err error

			if m.configFile != "" {
				// Use the specified config file as base
				configFiles, err = config.GetAllConfigFilesFromBase(m.configFile)
			} else {
				// Use the default config file as base
				configFiles, err = config.GetAllConfigFiles()
			}

			if err != nil || len(configFiles) <= 1 {
				// Only one config file (or error), go directly to add form
				var configFile string
				if len(configFiles) == 1 {
					configFile = configFiles[0]
				} else {
					configFile = m.configFile
				}
				m.addForm = NewAddForm(initialName, m.styles, m.width, m.height, configFile)
				m.viewMode = ViewAdd
				return m, m.addForm.Init()
			} else {
				// Multiple config files, show file selector
				fileSelectorForm, err := NewFileSelectorFromBase("Select config file to add host to:", m.styles, m.width, m.height, m.configFile)
				if err != nil {
					// Fallback to default behavior if file selector fails
					m.addForm = NewAddForm(initialName, m.styles, m.width, m.height, m.configFile)
					m.viewMode = ViewAdd
					return m, m.addForm.Init()
				} else {
					m.fileSelectorForm = fileSelectorForm
					m.viewMode = ViewFileSelector
					return m, m.fileSelectorForm.Init()
				}
			}
		}
	case "d":
		if !m.searchMode && !m.deleteMode {
			// Delete the selected host
			cursor := m.table.Cursor()
			if cursor >= 0 && cursor < len(m.filteredHosts) {
				// Get the host at the cursor position (which corresponds to filteredHosts index)
				targetHost := &m.filteredHosts[cursor]

				m.deleteMode = true
				m.deleteHost = targetHost
				m.table.Blur()
				return m, nil
			}
		}
	case "p":
		if !m.searchMode && !m.deleteMode {
			if len(m.selectedHosts) > 0 {
				m.setStatus(fmt.Sprintf(i18n.T("main.ping_selected"), len(m.selectedHosts)))
				return m, m.startPingSelectedCmd()
			}
			// Ping all hosts
			return m, m.startPingAllCmd()
		}
	case "f":
		if !m.searchMode && !m.deleteMode {
			// Port forwarding for the selected host
			selected := m.table.SelectedRow()
			if len(selected) > 0 {
				hostName := extractHostNameFromTableRow(selected[0]) // Extract hostname from first column
				m.portForwardForm = NewPortForwardForm(hostName, m.styles, m.width, m.height, m.configFile, m.historyManager)
				m.viewMode = ViewPortForward
				return m, m.portForwardForm.Init()
			}
		}
	case "t":
		if !m.searchMode && !m.deleteMode {
			// Open serial device manager
			m.serialForm = NewSerialForm(m.styles, m.width, m.height)
			m.viewMode = ViewSerial
			return m, nil
		}
	case "T":
		if !m.searchMode && !m.deleteMode {
			// Open telnet device manager
			m.telnetForm = NewTelnetForm(m.styles, m.width, m.height)
			m.viewMode = ViewTelnet
			return m, nil
		}
	case "F":
		if !m.searchMode && !m.deleteMode {
			// Open FTP site manager (uppercase; avoid colliding with f = port-forward)
			m.ftpSitesForm = NewFTPSitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewFTP
			return m, nil
		}
	case "W":
		if !m.searchMode && !m.deleteMode {
			// Open WebDAV site manager (uppercase; avoid colliding with w = tag drawer)
			m.webdavSitesForm = NewWebDAVSitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewWebDAV
			return m, nil
		}
	case "O":
		if !m.searchMode && !m.deleteMode {
			// Open S3 site manager
			m.s3SitesForm = NewS3SitesForm(m.styles, m.width, m.height)
			m.viewMode = ViewS3
			return m, nil
		}
	case "b":
		if !m.searchMode && !m.deleteMode {
			// Open standalone local file browser
			cwd, err := os.Getwd()
			if err != nil {
				cwd = ""
			}
			m.localBrowserForm = NewLocalBrowserForm(m.styles, m.width, m.height, cwd)
			m.viewMode = ViewLocalBrowser
			return m, nil
		}
	case "]":
		if !m.searchMode && !m.deleteMode {
			// Next protocol tab (Serial)
			m.serialForm = NewSerialForm(m.styles, m.width, m.height)
			m.viewMode = ViewSerial
			return m, nil
		}
	case "[":
		if !m.searchMode && !m.deleteMode {
			// Previous protocol tab (Local Browser)
			cwd, err := os.Getwd()
			if err != nil {
				cwd = ""
			}
			m.localBrowserForm = NewLocalBrowserForm(m.styles, m.width, m.height, cwd)
			m.viewMode = ViewLocalBrowser
			return m, nil
		}
	case "g", "home":
		if !m.searchMode && !m.deleteMode {
			m.table.SetCursor(0)
			return m, nil
		}
	case "G", "end":
		if !m.searchMode && !m.deleteMode {
			hostsToShow := m.filteredHosts
			if hostsToShow == nil {
				hostsToShow = m.hosts
			}
			if len(hostsToShow) > 0 {
				m.table.SetCursor(len(hostsToShow) - 1)
			}
			return m, nil
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if !m.searchMode && !m.deleteMode {
			idx := int(key[0] - '1')
			hostsToShow := m.filteredHosts
			if hostsToShow == nil {
				hostsToShow = m.hosts
			}
			if idx < len(hostsToShow) {
				m.table.SetCursor(idx)
			}
			return m, nil
		}
	case "E":
		if !m.searchMode && !m.deleteMode {
			cfgPath := m.configFile
			if cfgPath == "" {
				if def, err := config.GetDefaultSSHConfigPath(); err == nil {
					cfgPath = def
				}
			}
			if cfgPath != "" {
				editor := os.Getenv("EDITOR")
				if editor == "" {
					editor = os.Getenv("VISUAL")
				}
				if editor == "" {
					if runtime.GOOS == "windows" {
						editor = "notepad"
					} else {
						editor = "vim"
						if _, err := exec.LookPath("vim"); err != nil {
							editor = "nano"
						}
					}
				}
				cmd := exec.Command(editor, cfgPath)
				return m, execProcess(cmd, func(err error) tea.Msg {
					return reloadConfigMsg{}
				})
			}
		}
	case "o":
		if !m.searchMode && !m.deleteMode {
			// Open SFTP file browser for the selected host
			selected := m.table.SelectedRow()
			if len(selected) > 0 {
				hostName := extractHostNameFromTableRow(selected[0])
				layout := config.SFTPLayoutDual
				if m.appConfig != nil {
					layout = config.NormalizeSFTPLayout(m.appConfig.SFTPLayout)
				}
				m.sftpForm = NewSFTPFormWithLayout(m.styles, m.width, m.height, hostName, m.configFile, layout)
				m.viewMode = ViewSFTP
				return m, m.sftpForm.Init()
			}
		}
	case "h":
		if !m.searchMode && !m.deleteMode {
			// Show help
			m.helpPrevView = ViewList
			m.helpForm = NewHelpForm(m.styles, m.width, m.height, m.currentVersion)
			m.viewMode = ViewHelp
			return m, nil
		}
	case "H":
		if !m.searchMode && !m.deleteMode {
			// Toggle visibility of hidden hosts
			m.showHidden = !m.showHidden
			m.hosts = m.sortHosts(m.applyVisibilityFilter(m.allHosts))
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.updateTableRows()
			return m, nil
		}
	case "s":
		if !m.searchMode && !m.deleteMode {
			// Cycle through all sort modes (Name -> Hostname -> Tags -> Last Login)
			m.sortMode = (m.sortMode + 1) % NumSortModes
			if err := m.persistSortMode(); err != nil {
				m.setStatus(fmt.Sprintf("failed to save sort preference: %v", err))
			}
			// Re-apply the current filter with the new sort mode
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.updateTableRows()
			return m, nil
		}
	case "r":
		if !m.searchMode && !m.deleteMode {
			// Switch to sort by recent (last used)
			m.sortMode = SortByLastUsed
			if err := m.persistSortMode(); err != nil {
				m.setStatus(fmt.Sprintf("failed to save sort preference: %v", err))
			}
			// Re-apply the current filter with the new sort mode
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.updateTableRows()
			return m, nil
		}
	case "n", "N":
		if m.deleteMode {
			m.deleteMode = false
			m.deleteHost = nil
			m.table.Focus()
			return m, nil
		}
		if !m.searchMode {
			// Switch to sort by name
			m.sortMode = SortByName
			if err := m.persistSortMode(); err != nil {
				m.setStatus(fmt.Sprintf("failed to save sort preference: %v", err))
			}
			// Re-apply the current filter with the new sort mode
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.updateTableRows()
			return m, nil
		}
	case "S":
		if !m.searchMode && !m.deleteMode {
			m.settingsForm = NewSettingsForm(m.styles, m.width, m.height, m.appConfig)
			m.viewMode = ViewSettings
			return m, m.settingsForm.Init()
		}
	case "U":
		if !m.searchMode && !m.deleteMode {
			// Open the self-update modal; requires a known update.
			if m.updateInfo != nil && m.updateInfo.Available {
				m.updateForm = NewUpdateForm(m.styles, m.width, m.height, m.updateInfo.CurrentVer, m.updateInfo.LatestVer, m.updateInfo.ReleaseURL)
				m.viewMode = ViewUpdate
			} else {
				m.setStatus(i18n.T("update.none_toast"))
			}
			return m, nil
		}
	case "x":
		if !m.searchMode && !m.deleteMode {
			var targetNames []string
			if len(m.selectedHosts) > 0 {
				for _, h := range m.getSelectedHosts() {
					targetNames = append(targetNames, h.Name)
				}
			} else {
				selected := m.table.SelectedRow()
				if len(selected) > 0 {
					targetNames = append(targetNames, extractHostNameFromTableRow(selected[0]))
				}
			}
			if len(targetNames) > 0 {
				m.snippetForm = NewSnippetFormForHosts(m.styles, m.width, m.height, targetNames, m.configFile)
				m.viewMode = ViewSnippet
				return m, textinput.Blink
			}
		}
	}

	// Update the appropriate component based on mode
	if m.searchMode {
		oldValue := m.searchInput.Value()
		m.searchInput, cmd = m.searchInput.Update(msg)
		// Update filtered hosts only if the search value has changed
		if m.searchInput.Value() != oldValue {
			currentCursor := m.table.Cursor()
			m.filteredHosts = m.filterHosts(m.searchInput.Value())
			m.updateTableRows()
			// If the current cursor position is beyond the filtered results, reset to 0
			if currentCursor >= len(m.filteredHosts) && len(m.filteredHosts) > 0 {
				m.table.SetCursor(0)
			}
		}
	} else {
		// Only update table if there are hosts to display
		// This prevents panic when navigating with arrow keys on empty host list
		hostsToShow := m.filteredHosts
		if hostsToShow == nil {
			hostsToShow = m.hosts
		}
		if len(hostsToShow) > 0 {
			m.table, cmd = m.table.Update(msg)
		} else {
			// When host list is empty, ignore navigation keys to prevent panic
			// but still allow other key bindings to work
			cmd = nil
		}
	}

	return m, cmd
}

// confirmDeleteHost performs the pending SSH host deletion and refreshes the
// list. Shared by Enter and Y on the centered confirmation dialog.
func (m Model) confirmDeleteHost() (tea.Model, tea.Cmd) {
	var err error
	if m.deleteHost != nil {
		// Only clear the saved password once the host record is really gone:
		// a failed config write must not leave a saved host passwordless.
		// The FTP/WebDAV/Telnet site managers already guard this; SSH did not.
		if err = config.DeleteSSHHostWithLine(*m.deleteHost); err == nil {
			_ = credential.DeletePassword(m.deleteHost.Name)
		}
	}
	if err != nil {
		m.deleteMode = false
		m.deleteHost = nil
		m.table.Focus()
		return m, m.flashError(err)
	}

	// Refresh the hosts list.
	_ = m.reloadHosts()
	m.deleteMode = false
	m.deleteHost = nil
	m.table.Focus()
	return m, nil
}

// reloadHosts reloads SSH hosts from config, applies visibility filter and sorting, and updates table rows.
func (m *Model) reloadHosts() error {
	var hosts []config.SSHHost
	var parseErr error
	if m.configFile != "" {
		hosts, parseErr = config.ParseSSHConfigFile(m.configFile)
	} else {
		hosts, parseErr = config.ParseSSHConfig()
	}
	if parseErr != nil {
		return parseErr
	}
	m.allHosts = hosts
	m.hosts = m.sortHosts(m.applyVisibilityFilter(hosts))

	// Reapply search filter if there is one active.
	if m.searchInput.Value() != "" {
		m.filteredHosts = m.filterHosts(m.searchInput.Value())
	} else {
		m.filteredHosts = m.hosts
	}

	m.updateTableRows()
	return nil
}

// buildSSHEnv constructs the environment for the SSH command, injecting
// SSH_ASKPASS variables when a saved password exists for the host.
// It shares the CLI's credential.AskpassEnv helper so stale askpass values
// inherited from the shell can never shadow ctty's own.
func buildSSHEnv(hostName string) []string {
	return credential.AskpassEnv(os.Environ(), hostName)
}

// configureSSHAskpass installs ctty's askpass environment on an ssh command
// and relaxes BatchMode only when a saved password is available. OpenSSH's
// BatchMode=yes disables password and keyboard-interactive authentication
// outright, so injecting SSH_ASKPASS_REQUIRE=force without -o BatchMode=no
// makes saved passwords fail whenever ~/.ssh/config sets BatchMode yes. The
// options are inserted before the "--" delimiter so they apply to the ssh
// client rather than the destination or remote command.
func configureSSHAskpass(cmd *exec.Cmd, hostName string) {
	env := buildSSHEnv(hostName)
	opts := credential.AskpassAuthOptions(env)
	if len(opts) > 0 {
		idx := len(cmd.Args)
		for i, arg := range cmd.Args {
			if arg == "--" {
				idx = i
				break
			}
		}
		args := make([]string, 0, len(cmd.Args)+len(opts))
		args = append(args, cmd.Args[:idx]...)
		args = append(args, opts...)
		args = append(args, cmd.Args[idx:]...)
		cmd.Args = args
	}
	cmd.Env = env
}

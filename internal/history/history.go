package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/zsuroy/ctty/internal/config"
)

// ConnectionHistory represents the history of SSH connections
type ConnectionHistory struct {
	Connections map[string]ConnectionInfo `json:"connections"`
}

// PortForwardConfig stores port forwarding configuration
type PortForwardConfig struct {
	Type        string `json:"type"` // "local", "remote", "dynamic"
	LocalPort   string `json:"local_port"`
	RemoteHost  string `json:"remote_host"`
	RemotePort  string `json:"remote_port"`
	BindAddress string `json:"bind_address"`
}

// ConnectionInfo stores information about a specific connection
type ConnectionInfo struct {
	HostName       string             `json:"host_name"`
	LastConnect    time.Time          `json:"last_connect"`
	ConnectCount   int                `json:"connect_count"`
	PortForwarding *PortForwardConfig `json:"port_forwarding,omitempty"`
}

// HistoryManager manages the connection history
type HistoryManager struct {
	// mu guards history so concurrent record calls (for example the port
	// forward path and the plain connect path) cannot race on the map.
	mu          sync.Mutex
	historyPath string
	history     *ConnectionHistory
}

// NewHistoryManager creates a new history manager
func NewHistoryManager() (*HistoryManager, error) {
	configDir, err := config.GetcttyConfigDir()
	if err != nil {
		return nil, err
	}

	// Ensure config dir exists
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return nil, err
	}

	historyPath := filepath.Join(configDir, "ctty_history.json")

	// Migration: check if old history file exists and migrate it
	if err := migrateOldHistoryFile(historyPath); err != nil {
		// Don't fail if migration fails, just log it
		// In a production environment, you might want to log this properly
	}

	return newHistoryManagerAt(historyPath), nil
}

// newHistoryManagerAt builds a manager backed by historyPath.
//
// Loading never fails: a missing, empty or corrupted file simply means we start
// with an empty history. Connection history is a convenience cache, so it must
// never be able to break startup. It used to: an unreadable file surfaced as
// "Warning: Could not initialize history manager: invalid character '}'
// after top-level value" and silently disabled the feature for the session.
func newHistoryManagerAt(historyPath string) *HistoryManager {
	hm := &HistoryManager{
		historyPath: historyPath,
		history:     &ConnectionHistory{Connections: make(map[string]ConnectionInfo)},
	}

	hm.loadHistory()

	return hm
}

// migrateOldHistoryFile migrates the old history file from ~/.ssh to ~/.config/ctty
// TODO: Remove this migration logic in v2.0.0 (introduced in v1.6.0)
func migrateOldHistoryFile(newHistoryPath string) error {
	// Check if new file already exists, skip migration
	if _, err := os.Stat(newHistoryPath); err == nil {
		return nil // New file exists, no migration needed
	}

	// Get old history file path - use same logic as SSH config location
	sshDir, err := config.GetSSHDirectory()
	if err != nil {
		return err
	}
	oldHistoryPath := filepath.Join(sshDir, "ctty_history.json")

	// Check if old file exists
	if _, err := os.Stat(oldHistoryPath); os.IsNotExist(err) {
		return nil // Old file doesn't exist, nothing to migrate
	}

	// Read old file
	data, err := os.ReadFile(oldHistoryPath)
	if err != nil {
		return err
	}

	// Never propagate a corrupted legacy file into the new location: it would
	// only move the corruption forward and poison every future startup.
	if len(bytes.TrimSpace(data)) > 0 && !json.Valid(data) {
		return fmt.Errorf("skip migrating corrupted history file %s", oldHistoryPath)
	}

	// Write to new location
	if err := config.AtomicWriteFile(newHistoryPath, data, 0644); err != nil {
		return err
	}

	// Remove old file only if write was successful
	if err := os.Remove(oldHistoryPath); err != nil {
		// Don't fail if we can't remove the old file
		// The migration was successful even if cleanup failed
	}

	return nil
}

// loadHistory loads the connection history from the JSON file.
//
// A missing file is not an error. A file carrying trailing garbage after a
// valid top-level object is salvaged and rewritten clean; that trailing junk is
// exactly what a torn write looks like (a shorter write landing on top of a
// longer one). Anything else unreadable is backed up next to the file so it can
// be inspected, and we continue with an empty history.
func (hm *HistoryManager) loadHistory() {
	data, err := os.ReadFile(hm.historyPath)
	if err != nil {
		return // Missing or unreadable file - start empty
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return
	}

	var loaded ConnectionHistory
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&loaded); err != nil {
		hm.backupUnreadableFile(data)
		return
	}

	if loaded.Connections == nil {
		loaded.Connections = make(map[string]ConnectionInfo)
	}
	hm.history = &loaded

	// Leftover bytes after the top-level value mean the file was damaged.
	// Persist the salvaged version now so the junk does not survive restarts.
	if rest := bytes.TrimSpace(data[dec.InputOffset():]); len(rest) > 0 {
		_ = hm.saveHistory()
	}
}

// backupUnreadableFile keeps a copy of a corrupted history file for debugging.
func (hm *HistoryManager) backupUnreadableFile(data []byte) {
	backupPath := fmt.Sprintf("%s.corrupt-%d", hm.historyPath, time.Now().Unix())
	_ = os.WriteFile(backupPath, data, 0600) // Best effort only
}

// saveHistory saves the connection history to the JSON file.
func (hm *HistoryManager) saveHistory() error {
	data, err := json.MarshalIndent(hm.history, "", "  ")
	if err != nil {
		return err
	}

	// Same temp-file + rename path used by every other ctty config file, so a
	// crash or a concurrent writer can never leave a torn JSON file behind.
	return config.AtomicWriteFile(hm.historyPath, data, 0600)
}

// RecordConnection records a new connection for the specified host
func (hm *HistoryManager) RecordConnection(hostName string) error {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	hm.recordConnectionLocked(hostName, nil)

	return hm.saveHistory()
}

// recordConnectionLocked updates the record for hostName. Callers must hold mu.
func (hm *HistoryManager) recordConnectionLocked(hostName string, pf *PortForwardConfig) {
	now := time.Now()

	if conn, exists := hm.history.Connections[hostName]; exists {
		// Update existing connection
		conn.LastConnect = now
		conn.ConnectCount++
		if pf != nil {
			conn.PortForwarding = pf
		}
		hm.history.Connections[hostName] = conn
		return
	}

	// Create new connection record
	hm.history.Connections[hostName] = ConnectionInfo{
		HostName:       hostName,
		LastConnect:    now,
		ConnectCount:   1,
		PortForwarding: pf,
	}
}

// GetLastConnectionTime returns the last connection time for a host
func (hm *HistoryManager) GetLastConnectionTime(hostName string) (time.Time, bool) {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	return hm.lastConnectionTimeLocked(hostName)
}

// lastConnectionTimeLocked is the lock-free body of GetLastConnectionTime.
func (hm *HistoryManager) lastConnectionTimeLocked(hostName string) (time.Time, bool) {
	if conn, exists := hm.history.Connections[hostName]; exists {
		return conn.LastConnect, true
	}
	return time.Time{}, false
}

// GetConnectionCount returns the total number of connections for a host
func (hm *HistoryManager) GetConnectionCount(hostName string) int {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	return hm.connectionCountLocked(hostName)
}

// connectionCountLocked is the lock-free body of GetConnectionCount.
func (hm *HistoryManager) connectionCountLocked(hostName string) int {
	if conn, exists := hm.history.Connections[hostName]; exists {
		return conn.ConnectCount
	}
	return 0
}

// SortHostsByLastUsed sorts hosts by their last connection time (most recent first)
func (hm *HistoryManager) SortHostsByLastUsed(hosts []config.SSHHost) []config.SSHHost {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	sorted := make([]config.SSHHost, len(hosts))
	copy(sorted, hosts)

	sort.Slice(sorted, func(i, j int) bool {
		timeI, existsI := hm.lastConnectionTimeLocked(sorted[i].Name)
		timeJ, existsJ := hm.lastConnectionTimeLocked(sorted[j].Name)

		// If both have history, sort by most recent first
		if existsI && existsJ {
			return timeI.After(timeJ)
		}

		// Hosts with history come before hosts without history
		if existsI && !existsJ {
			return true
		}
		if !existsI && existsJ {
			return false
		}

		// If neither has history, sort alphabetically
		return sorted[i].Name < sorted[j].Name
	})

	return sorted
}

// SortHostsByMostUsed sorts hosts by their connection count (most used first)
func (hm *HistoryManager) SortHostsByMostUsed(hosts []config.SSHHost) []config.SSHHost {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	sorted := make([]config.SSHHost, len(hosts))
	copy(sorted, hosts)

	sort.Slice(sorted, func(i, j int) bool {
		countI := hm.connectionCountLocked(sorted[i].Name)
		countJ := hm.connectionCountLocked(sorted[j].Name)

		// If counts are different, sort by count (highest first)
		if countI != countJ {
			return countI > countJ
		}

		// If counts are equal, sort by most recent
		timeI, existsI := hm.lastConnectionTimeLocked(sorted[i].Name)
		timeJ, existsJ := hm.lastConnectionTimeLocked(sorted[j].Name)

		if existsI && existsJ {
			return timeI.After(timeJ)
		}

		// If neither has history, sort alphabetically
		return sorted[i].Name < sorted[j].Name
	})

	return sorted
}

// CleanupOldEntries removes connection history for hosts that no longer exist
func (hm *HistoryManager) CleanupOldEntries(currentHosts []config.SSHHost) error {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	// Create a set of current host names
	currentHostNames := make(map[string]bool)
	for _, host := range currentHosts {
		currentHostNames[host.Name] = true
	}

	// Remove entries for hosts that no longer exist
	for hostName := range hm.history.Connections {
		if !currentHostNames[hostName] {
			delete(hm.history.Connections, hostName)
		}
	}

	return hm.saveHistory()
}

// GetAllConnectionsInfo returns all connection information sorted by last connection time
func (hm *HistoryManager) GetAllConnectionsInfo() []ConnectionInfo {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	var connections []ConnectionInfo
	for _, conn := range hm.history.Connections {
		connections = append(connections, conn)
	}

	sort.Slice(connections, func(i, j int) bool {
		return connections[i].LastConnect.After(connections[j].LastConnect)
	})

	return connections
}

// RecordPortForwarding saves port forwarding configuration for a host
func (hm *HistoryManager) RecordPortForwarding(hostName, forwardType, localPort, remoteHost, remotePort, bindAddress string) error {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	portForwardConfig := &PortForwardConfig{
		Type:        forwardType,
		LocalPort:   localPort,
		RemoteHost:  remoteHost,
		RemotePort:  remotePort,
		BindAddress: bindAddress,
	}

	hm.recordConnectionLocked(hostName, portForwardConfig)

	return hm.saveHistory()
}

// GetPortForwardingConfig retrieves the last used port forwarding configuration for a host
func (hm *HistoryManager) GetPortForwardingConfig(hostName string) *PortForwardConfig {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	if conn, exists := hm.history.Connections[hostName]; exists {
		return conn.PortForwarding
	}
	return nil
}

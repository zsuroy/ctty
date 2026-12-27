package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type FTPLayout string

const (
	FTPLayoutDual   FTPLayout = "dual"
	FTPLayoutSingle FTPLayout = "single"
)

func (l FTPLayout) Valid() bool {
	return l == FTPLayoutDual || l == FTPLayoutSingle
}

func NormalizeFTPLayout(layout FTPLayout) FTPLayout {
	if layout.Valid() {
		return layout
	}
	return FTPLayoutDual
}

type SFTPLayout string

const (
	SFTPLayoutDual   SFTPLayout = "dual"
	SFTPLayoutSingle SFTPLayout = "single"
)

func (l SFTPLayout) Valid() bool {
	return l == SFTPLayoutDual || l == SFTPLayoutSingle
}

func NormalizeSFTPLayout(layout SFTPLayout) SFTPLayout {
	if layout.Valid() {
		return layout
	}
	return SFTPLayoutDual
}

type WebDAVLayout string

const (
	WebDAVLayoutDual   WebDAVLayout = "dual"
	WebDAVLayoutSingle WebDAVLayout = "single"
)

func (l WebDAVLayout) Valid() bool {
	return l == WebDAVLayoutDual || l == WebDAVLayoutSingle
}

func NormalizeWebDAVLayout(layout WebDAVLayout) WebDAVLayout {
	if layout.Valid() {
		return layout
	}
	return WebDAVLayoutDual
}

type S3Layout string

const (
	S3LayoutDual   S3Layout = "dual"
	S3LayoutSingle S3Layout = "single"
)

func (l S3Layout) Valid() bool {
	return l == S3LayoutDual || l == S3LayoutSingle
}

func NormalizeS3Layout(layout S3Layout) S3Layout {
	if layout.Valid() {
		return layout
	}
	return S3LayoutDual
}

// KeyBindings represents configurable key bindings for the application
type KeyBindings struct {
	// Quit keys - keys that will quit the application
	QuitKeys []string `json:"quit_keys"`

	// DisableEscQuit - if true, ESC key won't quit the application (useful for vim users)
	DisableEscQuit bool `json:"disable_esc_quit"`
}

// AppConfig represents the main application configuration
type AppConfig struct {
	CheckForUpdates *bool             `json:"check_for_updates,omitempty"`
	KeyBindings     KeyBindings       `json:"key_bindings"`
	TagColors       map[string]string `json:"tag_colors,omitempty"`
	Language        string            `json:"language,omitempty"`
	Theme           string            `json:"theme,omitempty"`
	FTPLayout       FTPLayout         `json:"ftp_layout,omitempty"`
	SFTPLayout      SFTPLayout        `json:"sftp_layout,omitempty"`
	WebDAVLayout    WebDAVLayout      `json:"webdav_layout,omitempty"`
	S3Layout        S3Layout          `json:"s3_layout,omitempty"`
	// SerialStartMode picks how serial devices open by default:
	// SerialStartAuto keeps the built-in default (the assistant monitor,
	// for both the TUI and 'ctty serial'); SerialStartAssistant /
	// SerialStartRaw force one everywhere. A device's own mode still wins
	// over this.
	SerialStartMode string `json:"serial_start_mode,omitempty"`
	// TelnetStartMode picks how telnet hosts open by default:
	// TelnetStartAuto keeps the built-in default (the assistant monitor,
	// for both the TUI and 'ctty telnet'); TelnetStartAssistant /
	// TelnetStartRaw force one everywhere. A host's own mode still wins
	// over this.
	TelnetStartMode string `json:"telnet_start_mode,omitempty"`
	// Quiet suppresses ctty's own informational output when connecting.
	Quiet bool `json:"quiet,omitempty"`
	// SortMode persists the host list ordering chosen with s/r/n.
	SortMode string `json:"sort_mode,omitempty"`
	// CorruptBackup is set in memory when a damaged file was moved aside and
	// defaults were restored. The UI uses it to tell the user what happened.
	CorruptBackup string `json:"-"`
}

// Default start modes. "auto" means the built-in default — the assistant
// monitor — for both the TUI and the standalone CLI verbs.
const (
	SerialStartAuto      = "auto"
	SerialStartAssistant = "assistant"
	SerialStartRaw       = "raw"
	TelnetStartAuto      = "auto"
	TelnetStartAssistant = "assistant"
	TelnetStartRaw       = "raw"
)

// normalizeStartMode canonicalises a stored global start mode, accepting the
// same aliases as serialconfig.NormalizeMode and telnetconfig.NormalizeMode
// (which cannot be imported here without a package cycle). Callers such as
// the TUI settings form rely on this to keep a hand-edited alias like
// "terminal" or "monitor" instead of collapsing it back to "auto".
func normalizeStartMode(mode string, auto, assistant, raw string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case assistant, "monitor", "assistant-monitor":
		return assistant
	case raw, "terminal", "passthrough", "direct":
		return raw
	}
	return auto
}

// NormalizeSerialStartMode maps stored values onto a known start mode,
// falling back to auto for empty or unrecognised values.
func NormalizeSerialStartMode(mode string) string {
	return normalizeStartMode(mode, SerialStartAuto, SerialStartAssistant, SerialStartRaw)
}

// NormalizeTelnetStartMode maps stored values onto a known start mode,
// falling back to auto for empty or unrecognised values.
func NormalizeTelnetStartMode(mode string) string {
	return normalizeStartMode(mode, TelnetStartAuto, TelnetStartAssistant, TelnetStartRaw)
}

// IsUpdateCheckEnabled returns true if the update check is enabled (default: true)
func (c *AppConfig) IsUpdateCheckEnabled() bool {
	if c == nil || c.CheckForUpdates == nil {
		return true
	}
	return *c.CheckForUpdates
}

// GetDefaultKeyBindings returns the default key bindings configuration
func GetDefaultKeyBindings() KeyBindings {
	return KeyBindings{
		QuitKeys:       []string{"q", "ctrl+c"}, // Default keeps current behavior minus ESC
		DisableEscQuit: false,                   // Default to false for backward compatibility
	}
}

// GetDefaultAppConfig returns the default application configuration
func GetDefaultAppConfig() AppConfig {
	return AppConfig{
		KeyBindings:     GetDefaultKeyBindings(),
		Theme:           "default",
		FTPLayout:       FTPLayoutDual,
		SFTPLayout:      SFTPLayoutDual,
		WebDAVLayout:    WebDAVLayoutDual,
		S3Layout:        S3LayoutDual,
		SerialStartMode: SerialStartAuto,
		TelnetStartMode: TelnetStartAuto,
	}
}

// GetAppConfigPath returns the path to the application config file
func GetAppConfigPath() (string, error) {
	configDir, err := GetcttyConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(configDir, "config.json"), nil
}

// corruptBackupStamp returns the timestamp used to name a recovery copy of a
// damaged config.json. Injectable so tests can force a deterministic collision.
var corruptBackupStamp = func() int64 { return time.Now().UnixNano() }

// nextCorruptBackupPath picks a free .corrupt-<stamp>[-<n>] path so two
// damaged config files handled within the same time window never overwrite
// an earlier recovery copy. If stat fails or every candidate is occupied,
// the last candidate is still returned so AtomicWriteFile reports the error.
func nextCorruptBackupPath(configPath string, stamp int64) string {
	backup := fmt.Sprintf("%s.corrupt-%d", configPath, stamp)
	for i := 1; i <= 100; i++ {
		if _, err := os.Lstat(backup); err != nil {
			return backup
		}
		backup = fmt.Sprintf("%s.corrupt-%d-%d", configPath, stamp, i)
	}
	return backup
}

// LoadAppConfig loads the application configuration from file
// If the file doesn't exist, it returns the default configuration
func LoadAppConfig() (*AppConfig, error) {
	configPath, err := GetAppConfigPath()
	if err != nil {
		return nil, err
	}

	// If config file doesn't exist, return default config and create the file
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		defaultConfig := GetDefaultAppConfig()

		// Create config directory if it doesn't exist
		configDir := filepath.Dir(configPath)
		if err := os.MkdirAll(configDir, 0755); err != nil {
			return nil, err
		}

		// Save default config to file
		if err := SaveAppConfig(&defaultConfig); err != nil {
			// If we can't save, just return the default config without erroring
			// This allows the app to work even if config file can't be created
			return &defaultConfig, nil
		}

		return &defaultConfig, nil
	}

	// Read existing config file
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var config AppConfig
	if err := json.Unmarshal(data, &config); err != nil {
		// A torn or hand-edited config must not silently wipe the user's
		// preferences: keep a dated copy, then start from clean defaults.
		//
		// The backup is the ONLY recovery copy of the user's settings, so it
		// must succeed before config.json is replaced. Otherwise a failing
		// backup (read-only dir, full disk, path occupied) would destroy the
		// original with nothing to restore from. Fail closed and leave the
		// corrupt file untouched for manual recovery in that case.
		backup := nextCorruptBackupPath(configPath, corruptBackupStamp())
		if err := AtomicWriteFile(backup, data, 0600); err != nil {
			return nil, fmt.Errorf("config file %s is corrupt and could not be backed up to %s; original left untouched: %w", configPath, backup, err)
		}
		clean := GetDefaultAppConfig()
		if err := SaveAppConfig(&clean); err != nil {
			// The user's data is safe in the backup, but do not pretend the
			// corrupt file was replaced when writing defaults failed.
			return nil, fmt.Errorf("config file %s is corrupt; backup saved to %s but defaults could not be written: %w", configPath, backup, err)
		}
		clean.CorruptBackup = backup
		return &clean, nil
	}

	// Validate and fill in missing fields with defaults
	config = mergeWithDefaults(config)

	return &config, nil
}

// SaveAppConfig saves the application configuration to file
func SaveAppConfig(config *AppConfig) error {
	if config == nil {
		return errors.New("config cannot be nil")
	}
	normalizeLayouts(config)

	configPath, err := GetAppConfigPath()
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	return AtomicWriteFile(configPath, data, 0600)
}

// normalizeLayouts keeps all four protocol layouts canonical on every write
// and load, so an invalid or missing WebDAV/S3 layout cannot be persisted.
func normalizeLayouts(config *AppConfig) {
	config.FTPLayout = NormalizeFTPLayout(config.FTPLayout)
	config.SFTPLayout = NormalizeSFTPLayout(config.SFTPLayout)
	config.WebDAVLayout = NormalizeWebDAVLayout(config.WebDAVLayout)
	config.S3Layout = NormalizeS3Layout(config.S3Layout)
}

// mergeWithDefaults ensures all required fields are set with defaults if missing
func mergeWithDefaults(config AppConfig) AppConfig {
	defaults := GetDefaultAppConfig()

	// If QuitKeys is empty, use defaults
	if len(config.KeyBindings.QuitKeys) == 0 {
		config.KeyBindings.QuitKeys = defaults.KeyBindings.QuitKeys
	}
	if config.Theme == "" {
		config.Theme = defaults.Theme
	}
	normalizeLayouts(&config)

	return config
}

// ShouldQuitOnKey checks if the given key should trigger quit based on configuration
func (kb *KeyBindings) ShouldQuitOnKey(key string) bool {
	// Special handling for ESC key
	if key == "esc" {
		return !kb.DisableEscQuit
	}

	// Check if key is in the quit keys list
	for _, quitKey := range kb.QuitKeys {
		if quitKey == key {
			return true
		}
	}

	return false
}

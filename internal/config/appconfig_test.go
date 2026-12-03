package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultKeyBindings(t *testing.T) {
	kb := GetDefaultKeyBindings()

	// Test default configuration
	if kb.DisableEscQuit {
		t.Error("Default configuration should allow ESC to quit (backward compatibility)")
	}

	// Test default quit keys
	expectedQuitKeys := []string{"q", "ctrl+c"}
	if len(kb.QuitKeys) != len(expectedQuitKeys) {
		t.Errorf("Expected %d quit keys, got %d", len(expectedQuitKeys), len(kb.QuitKeys))
	}

	for i, expected := range expectedQuitKeys {
		if i >= len(kb.QuitKeys) || kb.QuitKeys[i] != expected {
			t.Errorf("Expected quit key %s, got %s", expected, kb.QuitKeys[i])
		}
	}
}

func TestShouldQuitOnKey(t *testing.T) {
	tests := []struct {
		name           string
		keyBindings    KeyBindings
		key            string
		expectedResult bool
	}{
		{
			name: "Default config - ESC should quit",
			keyBindings: KeyBindings{
				QuitKeys:       []string{"q", "ctrl+c"},
				DisableEscQuit: false,
			},
			key:            "esc",
			expectedResult: true,
		},
		{
			name: "Disabled ESC quit - ESC should not quit",
			keyBindings: KeyBindings{
				QuitKeys:       []string{"q", "ctrl+c"},
				DisableEscQuit: true,
			},
			key:            "esc",
			expectedResult: false,
		},
		{
			name: "Q key should quit",
			keyBindings: KeyBindings{
				QuitKeys:       []string{"q", "ctrl+c"},
				DisableEscQuit: true,
			},
			key:            "q",
			expectedResult: true,
		},
		{
			name: "Ctrl+C should quit",
			keyBindings: KeyBindings{
				QuitKeys:       []string{"q", "ctrl+c"},
				DisableEscQuit: true,
			},
			key:            "ctrl+c",
			expectedResult: true,
		},
		{
			name: "Other keys should not quit",
			keyBindings: KeyBindings{
				QuitKeys:       []string{"q", "ctrl+c"},
				DisableEscQuit: true,
			},
			key:            "enter",
			expectedResult: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.keyBindings.ShouldQuitOnKey(tt.key)
			if result != tt.expectedResult {
				t.Errorf("ShouldQuitOnKey(%q) = %v, expected %v", tt.key, result, tt.expectedResult)
			}
		})
	}
}

func TestAppConfigBasics(t *testing.T) {
	// Test default config creation
	defaultConfig := GetDefaultAppConfig()

	if defaultConfig.KeyBindings.DisableEscQuit {
		t.Error("Default configuration should allow ESC to quit")
	}

	expectedQuitKeys := []string{"q", "ctrl+c"}
	if len(defaultConfig.KeyBindings.QuitKeys) != len(expectedQuitKeys) {
		t.Errorf("Expected %d quit keys, got %d", len(expectedQuitKeys), len(defaultConfig.KeyBindings.QuitKeys))
	}

	// CheckForUpdates should be nil by default
	if defaultConfig.CheckForUpdates != nil {
		t.Error("Default configuration should have CheckForUpdates as nil")
	}

	// IsUpdateCheckEnabled should return true by default
	if !defaultConfig.IsUpdateCheckEnabled() {
		t.Error("IsUpdateCheckEnabled should return true when CheckForUpdates is nil")
	}
}

func boolPtr(b bool) *bool {
	return &b
}

func TestIsUpdateCheckEnabled(t *testing.T) {
	tests := []struct {
		name     string
		config   *AppConfig
		expected bool
	}{
		{
			name:     "nil AppConfig returns true",
			config:   nil,
			expected: true,
		},
		{
			name:     "CheckForUpdates nil returns true",
			config:   &AppConfig{},
			expected: true,
		},
		{
			name:     "CheckForUpdates true returns true",
			config:   &AppConfig{CheckForUpdates: boolPtr(true)},
			expected: true,
		},
		{
			name:     "CheckForUpdates false returns false",
			config:   &AppConfig{CheckForUpdates: boolPtr(false)},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.config.IsUpdateCheckEnabled()
			if result != tt.expected {
				t.Errorf("IsUpdateCheckEnabled() = %v, expected %v", result, tt.expected)
			}
		})
	}
}

func TestMergeWithDefaults(t *testing.T) {
	// Test config with missing QuitKeys
	incompleteConfig := AppConfig{
		KeyBindings: KeyBindings{
			DisableEscQuit: true,
			// QuitKeys is missing
		},
	}

	mergedConfig := mergeWithDefaults(incompleteConfig)

	// Should preserve DisableEscQuit
	if !mergedConfig.KeyBindings.DisableEscQuit {
		t.Error("Should preserve DisableEscQuit as true")
	}

	// Should fill in default QuitKeys
	expectedQuitKeys := []string{"q", "ctrl+c"}
	if len(mergedConfig.KeyBindings.QuitKeys) != len(expectedQuitKeys) {
		t.Errorf("Expected %d quit keys, got %d", len(expectedQuitKeys), len(mergedConfig.KeyBindings.QuitKeys))
	}
}

func TestSaveAndLoadAppConfigIntegration(t *testing.T) {
	// Create a temporary directory for testing
	tempDir, err := os.MkdirTemp("", "ctty_test")
	if err != nil {
		t.Fatalf("Failed to create temp directory: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Create a custom config file directly in temp directory
	configPath := filepath.Join(tempDir, "config.json")

	customConfig := AppConfig{
		CheckForUpdates: boolPtr(false),
		KeyBindings: KeyBindings{
			QuitKeys:       []string{"q"},
			DisableEscQuit: true,
		},
	}

	// Save config directly to file
	data, err := json.MarshalIndent(customConfig, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	err = os.WriteFile(configPath, data, 0644)
	if err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	// Read and unmarshal config
	readData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("Failed to read config file: %v", err)
	}

	var loadedConfig AppConfig
	err = json.Unmarshal(readData, &loadedConfig)
	if err != nil {
		t.Fatalf("Failed to unmarshal config: %v", err)
	}

	// Verify the loaded config matches what we saved
	if !loadedConfig.KeyBindings.DisableEscQuit {
		t.Error("DisableEscQuit should be true")
	}

	if len(loadedConfig.KeyBindings.QuitKeys) != 1 || loadedConfig.KeyBindings.QuitKeys[0] != "q" {
		t.Errorf("Expected quit keys to be ['q'], got %v", loadedConfig.KeyBindings.QuitKeys)
	}

	// Verify CheckForUpdates is correctly persisted and reloaded
	if loadedConfig.CheckForUpdates == nil {
		t.Fatal("CheckForUpdates should not be nil after round-trip")
	}
	if *loadedConfig.CheckForUpdates != false {
		t.Errorf("CheckForUpdates should be false after round-trip, got %v", *loadedConfig.CheckForUpdates)
	}
	if loadedConfig.IsUpdateCheckEnabled() {
		t.Error("IsUpdateCheckEnabled should return false when CheckForUpdates is false")
	}
}

func TestAppConfigTagColors(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "ctty_tag_colors_test")
	if err != nil {
		t.Fatalf("Failed to create temp directory: %v", err)
	}
	defer os.RemoveAll(tempDir)

	configPath := filepath.Join(tempDir, "config.json")
	customConfig := AppConfig{
		TagColors: map[string]string{
			"production": "#EF4444",
			"database":   "#8B5CF6",
		},
	}

	data, err := json.MarshalIndent(customConfig, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}

	err = os.WriteFile(configPath, data, 0644)
	if err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	readData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("Failed to read config file: %v", err)
	}

	var loadedConfig AppConfig
	err = json.Unmarshal(readData, &loadedConfig)
	if err != nil {
		t.Fatalf("Failed to unmarshal config: %v", err)
	}

	if len(loadedConfig.TagColors) != 2 {
		t.Fatalf("Expected 2 tag colors, got %d", len(loadedConfig.TagColors))
	}
	if loadedConfig.TagColors["production"] != "#EF4444" {
		t.Errorf("Expected production tag color #EF4444, got %s", loadedConfig.TagColors["production"])
	}
	if loadedConfig.TagColors["database"] != "#8B5CF6" {
		t.Errorf("Expected database tag color #8B5CF6, got %s", loadedConfig.TagColors["database"])
	}
}

func TestAppConfigTheme(t *testing.T) {
	cfg := GetDefaultAppConfig()
	if cfg.Theme != "default" {
		t.Errorf("Expected default theme to be 'default', got %q", cfg.Theme)
	}

	merged := mergeWithDefaults(AppConfig{})
	if merged.Theme != "default" {
		t.Errorf("Expected merged empty theme to be 'default', got %q", merged.Theme)
	}

	custom := mergeWithDefaults(AppConfig{Theme: "catppuccin"})
	if custom.Theme != "catppuccin" {
		t.Errorf("Expected custom theme 'catppuccin', got %q", custom.Theme)
	}
}

func TestAppConfigQuiet(t *testing.T) {
	cfg := GetDefaultAppConfig()
	if cfg.Quiet {
		t.Error("Expected default Quiet to be false")
	}

	merged := mergeWithDefaults(AppConfig{Quiet: true})
	if !merged.Quiet {
		t.Error("Expected mergeWithDefaults to preserve Quiet=true")
	}

	tempDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tempDir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", tempDir)
	t.Setenv("HOME", tempDir)

	toSave := GetDefaultAppConfig()
	toSave.Quiet = true
	if err := SaveAppConfig(&toSave); err != nil {
		t.Fatalf("SaveAppConfig failed: %v", err)
	}

	loaded, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig failed: %v", err)
	}
	if !loaded.Quiet {
		t.Error("Expected loaded Quiet to be true after round-trip")
	}
}

func TestLoadAppConfigBacksUpCorruptedFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)

	path, err := GetAppConfigPath()
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("config dir: %v", err)
	}
	damaged := []byte(`{"language":`)
	if err := os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatalf("write damaged config: %v", err)
	}

	cfg, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("damaged config should fall back to defaults, got %v", err)
	}
	if cfg.CorruptBackup == "" {
		t.Fatal("expected a backup path to report to the user")
	}
	backup, err := os.ReadFile(cfg.CorruptBackup)
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if string(backup) != string(damaged) {
		t.Fatalf("backup content = %q, want %q", backup, damaged)
	}

	// The replacement file must be clean so the next launch is quiet.
	again, err := LoadAppConfig()
	if err != nil || again.CorruptBackup != "" {
		t.Fatalf("second load = %+v, %v; want clean defaults", again, err)
	}
}

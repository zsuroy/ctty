package ui

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/i18n"
)

func seedRichAppConfig(t *testing.T) (string, []byte) {
	t.Helper()
	isolateAppConfigDir(t)

	path, err := config.GetAppConfigPath()
	if err != nil {
		t.Fatalf("GetAppConfigPath: %v", err)
	}
	rich := config.AppConfig{
		Language:        "zh",
		Theme:           "dark",
		FTPLayout:       config.FTPLayoutSingle,
		SFTPLayout:      config.SFTPLayoutSingle,
		WebDAVLayout:    config.WebDAVLayoutSingle,
		S3Layout:        config.S3LayoutSingle,
		SortMode:        "last_used",
		SerialStartMode: config.SerialStartRaw,
		TelnetStartMode: config.TelnetStartRaw,
		Quiet:           true,
	}
	check := false
	rich.CheckForUpdates = &check
	rich.TagColors = map[string]string{"prod": "#ff0000"}
	if err := config.SaveAppConfig(&rich); err != nil {
		t.Fatalf("seed SaveAppConfig: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	return path, before
}

func assertRichPreferences(t *testing.T, got *config.AppConfig) {
	t.Helper()
	if got.Language != "zh" || got.Theme != "dark" || got.SortMode != "last_used" {
		t.Fatalf("preferences lost: language=%q theme=%q sort=%q", got.Language, got.Theme, got.SortMode)
	}
	if got.SerialStartMode != config.SerialStartRaw || got.TelnetStartMode != config.TelnetStartRaw || !got.Quiet {
		t.Fatalf("start modes/quiet lost: serial=%q telnet=%q quiet=%v", got.SerialStartMode, got.TelnetStartMode, got.Quiet)
	}
	if got.CheckForUpdates == nil || *got.CheckForUpdates {
		t.Fatalf("check_for_updates lost: %v", got.CheckForUpdates)
	}
	if got.TagColors["prod"] != "#ff0000" {
		t.Fatalf("tag colors lost: %v", got.TagColors)
	}
}

func TestLayoutTogglePreservesOtherPreferences(t *testing.T) {
	i18n.SetLang("en")
	seedRichAppConfig(t)

	if err := persistFTPLayout(config.FTPLayoutDual); err != nil {
		t.Fatalf("persistFTPLayout: %v", err)
	}
	if err := persistSFTPLayout(config.SFTPLayoutDual); err != nil {
		t.Fatalf("persistSFTPLayout: %v", err)
	}
	if err := persistWebDAVLayout(config.WebDAVLayoutDual); err != nil {
		t.Fatalf("persistWebDAVLayout: %v", err)
	}
	if err := persistS3Layout(config.S3LayoutDual); err != nil {
		t.Fatalf("persistS3Layout: %v", err)
	}
	if err := (&Model{appConfig: &config.AppConfig{}, sortMode: SortByLastUsed}).persistSortMode(); err != nil {
		t.Fatalf("persistSortMode: %v", err)
	}

	got, err := config.LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig: %v", err)
	}
	assertRichPreferences(t, got)
	if got.FTPLayout != config.FTPLayoutDual || got.SFTPLayout != config.SFTPLayoutDual ||
		got.WebDAVLayout != config.WebDAVLayoutDual || got.S3Layout != config.S3LayoutDual ||
		got.SortMode != SortByLastUsed.Key() {
		t.Fatalf("updated fields not persisted: %+v", got)
	}
}

func TestPersistLayoutDoesNotOverwriteConfigOnLoadFailure(t *testing.T) {
	path, before := seedRichAppConfig(t)

	origLoad, origSave := loadAppConfig, saveAppConfig
	t.Cleanup(func() { loadAppConfig, saveAppConfig = origLoad, origSave })
	loadAppConfig = func() (*config.AppConfig, error) {
		return nil, errors.New("simulated config load failure")
	}
	saveCalls := 0
	saveAppConfig = func(cfg *config.AppConfig) error {
		saveCalls++
		return origSave(cfg)
	}

	cases := []struct {
		name string
		run  func() error
	}{
		{"ftp", func() error { return persistFTPLayout(config.FTPLayoutDual) }},
		{"sftp", func() error { return persistSFTPLayout(config.SFTPLayoutDual) }},
		{"webdav", func() error { return persistWebDAVLayout(config.WebDAVLayoutDual) }},
		{"s3", func() error { return persistS3Layout(config.S3LayoutDual) }},
		{"sort", func() error {
			return (&Model{appConfig: &config.AppConfig{}, sortMode: SortByLastUsed}).persistSortMode()
		}},
	}
	for _, tc := range cases {
		if err := tc.run(); err == nil || !strings.Contains(err.Error(), "simulated config load failure") {
			t.Fatalf("%s: expected load error, got %v", tc.name, err)
		}
	}
	if saveCalls != 0 {
		t.Fatalf("SaveAppConfig called %d times after failed load; config.json must not be overwritten", saveCalls)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config after failed load: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("config.json was overwritten with defaults after a failed load:\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestToggleLayoutReportsPersistenceFailure(t *testing.T) {
	i18n.SetLang("en")
	_, before := seedRichAppConfig(t)

	origLoad, origSave := loadAppConfig, saveAppConfig
	t.Cleanup(func() { loadAppConfig, saveAppConfig = origLoad, origSave })
	loadAppConfig = func() (*config.AppConfig, error) {
		return nil, errors.New("config file is locked")
	}
	saveCalls := 0
	saveAppConfig = func(cfg *config.AppConfig) error {
		saveCalls++
		return origSave(cfg)
	}

	m := NewFTPFormWithLayout(NewStyles(100), 100, 30, "site", config.FTPLayoutDual)
	_, _ = m.toggleLayout()
	if !strings.Contains(m.statusMsg, "failed to save layout preference") || !strings.Contains(m.statusMsg, "config file is locked") {
		t.Fatalf("expected persistence failure status, got %q", m.statusMsg)
	}
	if saveCalls != 0 {
		t.Fatalf("SaveAppConfig called %d times after failed load", saveCalls)
	}
	path, _ := config.GetAppConfigPath()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("config.json was overwritten after failed load")
	}
}

func TestPersistLayoutReportsSaveFailure(t *testing.T) {
	seedRichAppConfig(t)

	origLoad, origSave := loadAppConfig, saveAppConfig
	t.Cleanup(func() { loadAppConfig, saveAppConfig = origLoad, origSave })
	saveAppConfig = func(cfg *config.AppConfig) error {
		return errors.New("disk full")
	}

	if err := persistFTPLayout(config.FTPLayoutDual); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("expected save error to be surfaced, got %v", err)
	}
}

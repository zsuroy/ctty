package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/i18n"
)

func TestSettingsFormInitialization(t *testing.T) {
	enabled := false
	cfg := &config.AppConfig{
		Language:        "zh_CN",
		Theme:           "catppuccin",
		CheckForUpdates: &enabled,
		KeyBindings: config.KeyBindings{
			DisableEscQuit: true,
		},
		Quiet:      true,
		FTPLayout:  config.FTPLayoutSingle,
		SFTPLayout: config.SFTPLayoutSingle,
	}

	f := NewSettingsForm(NewStyles(80), 80, 24, cfg)
	if f.langVal != "zh_CN" {
		t.Errorf("expected langVal zh_CN, got %q", f.langVal)
	}
	if f.themeVal != "catppuccin" {
		t.Errorf("expected themeVal catppuccin, got %q", f.themeVal)
	}
	if f.updateVal != false {
		t.Errorf("expected updateVal false, got %v", f.updateVal)
	}
	if f.disableEscVal != true {
		t.Errorf("expected disableEscVal true, got %v", f.disableEscVal)
	}
	if f.quietVal != true {
		t.Errorf("expected quietVal true, got %v", f.quietVal)
	}
	if f.ftpLayoutVal != "single" {
		t.Errorf("expected ftpLayoutVal single, got %q", f.ftpLayoutVal)
	}
	if f.sftpLayoutVal != "single" {
		t.Errorf("expected sftpLayoutVal single, got %q", f.sftpLayoutVal)
	}
}

func TestSettingsFormRendering(t *testing.T) {
	for _, lang := range []string{i18n.LangZHCN, i18n.LangEN} {
		t.Run(lang, func(t *testing.T) {
			i18n.Init(lang)
			f := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{})
			f.Init()
			view := f.View()
			if view == "" {
				t.Fatal("expected non-empty settings view")
			}
			t.Logf("RENDERED VIEW:\n%s", view)

			// Verify key settings titles appear in rendered output
			for _, key := range []string{
				"settings.title",
				"settings.lang_label",
				"settings.theme_label",
				"settings.update_label",
			} {
				expected := i18n.T(key)
				if !strings.Contains(view, expected) {
					t.Errorf("view missing expected label %q", expected)
				}
			}
		})
	}
}

func TestSettingsFormCancel(t *testing.T) {
	f := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{})
	updated, cmd := f.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !updated.cancelled {
		t.Error("expected form to be cancelled on Esc")
	}
	if cmd == nil {
		t.Fatal("expected cancel cmd")
	}
	msg := cmd()
	closeMsg, ok := msg.(settingsCloseMsg)
	if !ok || closeMsg.Saved {
		t.Errorf("expected closeMsg with Saved=false, got %+v", msg)
	}
}

func TestSettingsFormShowsSaveError(t *testing.T) {
	f := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{})
	f.err = "disk full"
	view := f.View()
	if !strings.Contains(view, "disk full") {
		t.Fatalf("expected save error in settings view, got %q", view)
	}
}

func TestSettingsFormSave(t *testing.T) {
	cfg := &config.AppConfig{}
	f := NewSettingsForm(NewStyles(80), 80, 24, cfg)
	f.langVal = "en"
	f.themeVal = "dracula"
	f.updateVal = true
	f.quietVal = true

	cmd := f.saveSettings()
	if cmd == nil {
		t.Fatal("expected save cmd")
	}
	msg := cmd()
	closeMsg, ok := msg.(settingsCloseMsg)
	if !ok || !closeMsg.Saved {
		t.Fatalf("expected closeMsg with Saved=true, got %+v", msg)
	}
	if closeMsg.AppConfig.Language != "en" {
		t.Errorf("expected saved language en, got %q", closeMsg.AppConfig.Language)
	}
	if closeMsg.AppConfig.Theme != "dracula" {
		t.Errorf("expected saved theme dracula, got %q", closeMsg.AppConfig.Theme)
	}
	if !closeMsg.AppConfig.Quiet {
		t.Errorf("expected saved quiet true, got false")
	}
}

func TestSettingsFormWindowResize(t *testing.T) {
	f := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{})
	for _, size := range []struct{ w, h int }{
		{40, 15},
		{80, 24},
		{120, 40},
	} {
		f.Update(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		view := f.View()
		if view == "" {
			t.Errorf("empty view on size %dx%d", size.w, size.h)
		}
	}
}

func TestSettingsFormNavigation(t *testing.T) {
	f := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{})
	f.Init()

	expectedKeys := []string{"lang", "theme", "update", "esc", "quiet", "ftp", "sftp", "webdav", "s3", "serial_mode", "telnet_mode", "save"}

	// Check initial field
	if f.form.GetFocusedField().GetKey() != expectedKeys[0] {
		t.Fatalf("expected initial field %q, got %q", expectedKeys[0], f.form.GetFocusedField().GetKey())
	}

	// Navigate down with KeyDown
	for i := 1; i < len(expectedKeys); i++ {
		f.Update(tea.KeyMsg{Type: tea.KeyDown})
		got := f.form.GetFocusedField().GetKey()
		if got != expectedKeys[i] {
			t.Fatalf("step %d: expected field %q after KeyDown, got %q", i, expectedKeys[i], got)
		}
	}

	// Pressing down on the last field ("save") should stay on "save"
	f.Update(tea.KeyMsg{Type: tea.KeyDown})
	if got := f.form.GetFocusedField().GetKey(); got != "save" {
		t.Fatalf("expected to stay on 'save', got %q", got)
	}

	// Navigate back up with KeyUp
	for i := len(expectedKeys) - 2; i >= 0; i-- {
		f.Update(tea.KeyMsg{Type: tea.KeyUp})
		got := f.form.GetFocusedField().GetKey()
		if got != expectedKeys[i] {
			t.Fatalf("step back %d: expected field %q after KeyUp, got %q", i, expectedKeys[i], got)
		}
	}

	// Pressing up on the first field ("lang") should stay on "lang"
	f.Update(tea.KeyMsg{Type: tea.KeyUp})
	if got := f.form.GetFocusedField().GetKey(); got != "lang" {
		t.Fatalf("expected to stay on 'lang', got %q", got)
	}

	// Test 'j' and 'k' navigation
	f.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if got := f.form.GetFocusedField().GetKey(); got != "theme" {
		t.Fatalf("expected 'theme' after 'j', got %q", got)
	}
	f.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if got := f.form.GetFocusedField().GetKey(); got != "lang" {
		t.Fatalf("expected 'lang' after 'k', got %q", got)
	}

	// Test 'enter' advances on select
	f.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := f.form.GetFocusedField().GetKey(); got != "theme" {
		t.Fatalf("expected 'theme' after 'enter', got %q", got)
	}

	// Test 'tab' navigation
	f.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := f.form.GetFocusedField().GetKey(); got != "update" {
		t.Fatalf("expected 'update' after 'tab', got %q", got)
	}

	// Advance with Tab until "save"
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // esc
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // quiet
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // ftp
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // sftp
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // webdav
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // s3
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // serial_mode
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // telnet_mode
	f.Update(tea.KeyMsg{Type: tea.KeyTab}) // save
	if got := f.form.GetFocusedField().GetKey(); got != "save" {
		t.Fatalf("expected 'save' after tabs, got %q", got)
	}

	// Tab on "save" should loop back to "lang"
	f.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := f.form.GetFocusedField().GetKey(); got != "lang" {
		t.Fatalf("expected 'lang' after Tab on 'save' (loop), got %q", got)
	}

	// Shift+Tab on "lang" should loop to "save"
	f.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := f.form.GetFocusedField().GetKey(); got != "save" {
		t.Fatalf("expected 'save' after Shift+Tab on 'lang' (loop), got %q", got)
	}

	// Shift+Tab on "save" should go to "telnet_mode", then "serial_mode", then "s3"
	f.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := f.form.GetFocusedField().GetKey(); got != "telnet_mode" {
		t.Fatalf("expected 'telnet_mode' after Shift+Tab on 'save', got %q", got)
	}
	f.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := f.form.GetFocusedField().GetKey(); got != "serial_mode" {
		t.Fatalf("expected 'serial_mode' after Shift+Tab on 'telnet_mode', got %q", got)
	}

	// Shift+Tab on "serial_mode" should go to "s3"
	f.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := f.form.GetFocusedField().GetKey(); got != "s3" {
		t.Fatalf("expected 's3' after Shift+Tab on 'serial_mode', got %q", got)
	}

	// Shift+Tab on "s3" should go to "webdav"
	f.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := f.form.GetFocusedField().GetKey(); got != "webdav" {
		t.Fatalf("expected 'webdav' after Shift+Tab on 's3', got %q", got)
	}

	// Shift+Tab on "webdav" should go to "sftp"
	f.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got := f.form.GetFocusedField().GetKey(); got != "sftp" {
		t.Fatalf("expected 'sftp' after Shift+Tab on 'webdav', got %q", got)
	}
}

// TestSettingsFormAutoScrollCoversAllFields guards against a focused field
// being invisible on a short terminal. Every navigable field must have a
// title-key mapping so View() scrolls the viewport to keep it in sight; a
// missing case silently pins the viewport and makes the field look empty.
func TestSettingsFormAutoScrollCoversAllFields(t *testing.T) {
	i18n.Init(i18n.LangEN)
	defer i18n.Init(i18n.LangEN)

	// A short height forces the form into its scrolling viewport.
	f := NewSettingsForm(NewStyles(80), 80, 16, &config.AppConfig{})
	f.Init()

	labels := map[string]string{
		"lang":        "settings.lang_label",
		"theme":       "settings.theme_label",
		"update":      "settings.update_label",
		"esc":         "settings.esc_quit_label",
		"quiet":       "settings.quiet_label",
		"ftp":         "settings.ftp_layout_label",
		"sftp":        "settings.sftp_layout_label",
		"webdav":      "settings.webdav_layout_label",
		"s3":          "settings.s3_layout_label",
		"serial_mode": "settings.serial_mode_label",
		"telnet_mode": "settings.telnet_mode_label",
		"save":        "settings.save_prompt",
	}

	order := []string{"lang", "theme", "update", "esc", "quiet", "ftp", "sftp", "webdav", "s3", "serial_mode", "telnet_mode", "save"}

	// Walk every field and confirm the rendered viewport contains the label
	// of whichever field currently has focus. This fails on the fields whose
	// title-key mapping is missing (previously webdav and s3).
	for _, want := range order {
		for f.form.GetFocusedField().GetKey() != want {
			f.Update(tea.KeyMsg{Type: tea.KeyTab})
		}
		view := f.View()
		label := i18n.T(labels[want])
		if !strings.Contains(view, label) {
			t.Errorf("focused field %q is not visible after scroll; missing label %q.\nview:\n%s", want, label, view)
		}
	}
}

func TestSettingsFormHeaderAlwaysVisible(t *testing.T) {
	headerText := i18n.T("settings.title")

	for _, size := range []struct{ w, h int }{
		{80, 24},
		{60, 16},
		{50, 12},
		{100, 35},
	} {
		f := NewSettingsForm(NewStyles(size.w), size.w, size.h, &config.AppConfig{})
		f.Init()
		view := f.View()

		// View height must NOT exceed terminal height
		viewLines := strings.Split(view, "\n")
		if len(viewLines) > size.h {
			t.Errorf("size %dx%d: view height %d exceeds terminal height %d", size.w, size.h, len(viewLines), size.h)
		}

		// Top border corner (╭) and header must always be present in view
		if !strings.Contains(view, "╭") {
			t.Errorf("size %dx%d: top border corner (╭) not found in view", size.w, size.h)
		}
		if !strings.Contains(view, headerText) {
			t.Errorf("size %dx%d: header %q not found in view", size.w, size.h, headerText)
		}

		// Bottom border corner (╰) must always be present in view
		if !strings.Contains(view, "╰") {
			t.Errorf("size %dx%d: bottom border corner (╰) not found in view", size.w, size.h)
		}

		// Help keywords must always be present
		if !strings.Contains(view, "Esc") || !strings.Contains(view, "save") {
			t.Errorf("size %dx%d: help not found in view", size.w, size.h)
		}
	}
}

// TestSettingsFormLanguageLivePreview verifies that choosing another language
// immediately relabels the form (and that cancelling puts the old language
// back), so users do not have to save to discover what they selected.
func TestSettingsFormLanguageLivePreview(t *testing.T) {
	i18n.Init(i18n.LangEN)
	defer i18n.Init(i18n.LangEN)

	f := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{Language: i18n.LangEN})
	f.Init()
	englishLabel := i18n.T("settings.lang_label")

	// Real keyboard path: the focused language select starts at "en", so a
	// left arrow selects zh_CN and must relabel the whole form immediately.
	f.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if f.langVal != i18n.LangZHCN {
		t.Fatalf("left arrow did not select zh_CN, got %q", f.langVal)
	}
	if got := i18n.CurrentLang(); got != i18n.LangZHCN {
		t.Errorf("language preview did not switch i18n: got %q", got)
	}
	view := f.View()
	if !strings.Contains(view, i18n.T("settings.lang_label")) {
		t.Errorf("view missing Chinese lang label after preview:\n%s", view)
	}
	if strings.Contains(view, englishLabel) {
		t.Errorf("view still shows English label %q after preview", englishLabel)
	}

	// Rebuilding the form must keep the user's place in it.
	f.Update(tea.KeyMsg{Type: tea.KeyDown})
	if got := f.form.GetFocusedField().GetKey(); got != "theme" {
		t.Fatalf("expected focus on theme, got %q", got)
	}
	f.langVal = i18n.LangEN
	f.applyLanguagePreview()
	if got := f.form.GetFocusedField().GetKey(); got != "theme" {
		t.Errorf("language preview lost focus: got %q, want theme", got)
	}

	// Esc after a preview must put the original language back.
	g := NewSettingsForm(NewStyles(80), 80, 24, &config.AppConfig{Language: i18n.LangEN})
	g.Init()
	g.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if i18n.CurrentLang() != i18n.LangZHCN {
		t.Fatalf("setup: preview did not switch language")
	}
	g.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got := i18n.CurrentLang(); got != i18n.LangEN {
		t.Errorf("cancel did not restore language: got %q", got)
	}
}

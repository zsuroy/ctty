package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/i18n"
)

func firstNonEmptyLine(view string) string {
	for _, line := range strings.Split(view, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

func TestHelpFormTopBorderVisibleOnSmallHeight(t *testing.T) {
	i18n.SetLang("en")
	for _, h := range []int{10, 12, 14, 16, 18, 20, 24} {
		for _, w := range []int{40, 60, 80, 100} {
			help := NewHelpForm(NewStyles(w), w, h, "v0.5.0")
			view := help.View()
			first := firstNonEmptyLine(view)
			if !strings.Contains(first, "╭") {
				t.Errorf("w=%d h=%d: top border not visible, first line=%q", w, h, first)
			}
			lines := strings.Split(view, "\n")
			if len(lines) > h {
				t.Errorf("w=%d h=%d: view has %d lines, exceeds terminal height %d", w, h, len(lines), h)
			}
		}
	}
}

// TestHelpFormSurfacesAssistantKeys ensures the main help page advertises the
// serial/telnet assistant's headline shortcuts instead of a vague footnote.
// These two assistants are the flagship features added in v1.4.0; a bare
// "F12 in monitor" line gave new users no reason to explore them.
func TestHelpFormSurfacesAssistantKeys(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		i18n.SetLang(lang)
		help := NewHelpForm(NewStyles(160), 160, 60, "v1.4.3")
		view := help.View()

		for _, key := range []string{"help.serial_assistant", "help.telnet_assistant"} {
			desc := i18n.T(key)
			if !strings.Contains(view, desc) {
				t.Errorf("[%s] help view missing %q description: %q", lang, key, desc)
			}
			// The description must name concrete keys, not just point at F12.
			if !strings.Contains(desc, "F9") {
				t.Errorf("[%s] %q no longer advertises the quick-command key F9: %q", lang, key, desc)
			}
			if !strings.Contains(desc, "F12") {
				t.Errorf("[%s] %q no longer advertises the full key map (F12): %q", lang, key, desc)
			}
		}
	}
	i18n.SetLang("en")
}

func TestHelpFormIncludesV1Shortcuts(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		i18n.SetLang(lang)
		help := NewHelpForm(NewStyles(120), 120, 50, "v1.0.0")
		view := help.View()

		expectedKeys := []string{
			"v/P", "Space", "^A", "y", "[/]", "w", "c", "g/G", "1-9", "E",
		}
		for _, k := range expectedKeys {
			if !strings.Contains(view, k) {
				t.Errorf("[%s] help form missing shortcut %q:\n%s", lang, k, view)
			}
		}

		expectedDescriptions := []string{
			i18n.T("help.peek"),
			i18n.T("help.multi_select"),
			i18n.T("help.select_all"),
			i18n.T("help.copy_cmd"),
			i18n.T("help.protocol_tab"),
			i18n.T("help.tag_drawer"),
			i18n.T("help.clear_tag"),
			i18n.T("help.jump_top_bottom"),
			i18n.T("help.quick_jump"),
			i18n.T("help.edit_config"),
		}
		for _, desc := range expectedDescriptions {
			if !strings.Contains(view, desc) {
				t.Errorf("[%s] help form missing description %q:\n%s", lang, desc, view)
			}
		}
	}
	i18n.SetLang("en")
}

// TestHelpFormJumpNavigation checks that a long help page can be jumped to
// either end and always tells the user where in the page they are.
func TestHelpFormJumpNavigation(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		i18n.SetLang(lang)
		h := NewHelpForm(NewStyles(80), 80, 20, "v1.4.3")
		_ = h.View()
		if h.scrollOffset != 0 {
			t.Fatalf("[%s] expected initial offset 0, got %d", lang, h.scrollOffset)
		}

		// PgDn advances by a screenful, not the old fixed five lines.
		h.Update(tea.KeyMsg{Type: tea.KeyPgDown})
		_ = h.View()
		if h.scrollOffset <= 5 {
			t.Errorf("[%s] PgDn should scroll a screenful, got offset %d (page=%d)", lang, h.scrollOffset, h.pageSize)
		}

		h.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("G")})
		bottomView := h.View()
		if h.scrollOffset <= 0 {
			t.Errorf("[%s] G did not jump to the bottom: offset=%d", lang, h.scrollOffset)
		}
		if !strings.Contains(bottomView, "g/G") {
			t.Errorf("[%s] bottom view does not advertise g/G jumps:\n%s", lang, bottomView)
		}
		wantHint := "scroll ("
		if lang == "zh" {
			wantHint = "滚动 ("
		}
		if !strings.Contains(bottomView, wantHint) {
			t.Errorf("[%s] bottom view missing localized progress hint %q:\n%s", lang, wantHint, bottomView)
		}

		h.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
		_ = h.View()
		if h.scrollOffset != 0 {
			t.Errorf("[%s] g did not return to the top: offset=%d", lang, h.scrollOffset)
		}
	}
	i18n.SetLang("en")
}

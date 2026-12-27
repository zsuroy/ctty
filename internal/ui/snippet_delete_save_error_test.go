package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/i18n"
)

// isolateSnippetConfig points ctty's config dir at a private temp directory
// on every platform (Windows uses APPDATA; Unix uses XDG_CONFIG_HOME).
func isolateSnippetConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	return dir
}

func writeUserSnippets(t *testing.T, snippets []Snippet) string {
	t.Helper()
	dir := isolateSnippetConfig(t)
	cfgDir := filepath.Join(dir, "ctty")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(snippets)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "snippets.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return cfgDir
}

// TestSnippetDeleteReportsSaveFailure: a failed save must be shown to the
// user and must not make the in-memory list look like the snippet was deleted.
func TestSnippetDeleteReportsSaveFailure(t *testing.T) {
	i18n.SetLang("en")
	cfgDir := writeUserSnippets(t, []Snippet{
		{Name: "keep", Command: "echo keep"},
		{Name: "gone", Command: "echo gone"},
	})

	form := NewSnippetForm(NewStyles(80), 80, 24, "server1", "")
	if len(form.snippets) != len(builtinSnippets)+2 {
		t.Fatalf("expected %d snippets, got %d", len(builtinSnippets)+2, len(form.snippets))
	}
	form.cursor = form.userIdx + 1 // the "gone" snippet
	form.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if form.mode != snippetDeleteConfirm {
		t.Fatalf("expected delete confirmation, got mode %v", form.mode)
	}
	before := append([]Snippet(nil), form.snippets...)

	// Replace the config directory with a regular file so os.MkdirAll in
	// saveSnippets fails deterministically on every platform.
	if err := os.RemoveAll(cfgDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}

	form.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if form.err == "" {
		t.Fatal("expected the failed save to be surfaced as an error, got none")
	}
	if form.mode != snippetBrowse {
		t.Fatalf("expected to return to browse mode after failure, got %v", form.mode)
	}
	if !reflect.DeepEqual(form.snippets, before) {
		t.Fatalf("in-memory snippets changed despite failed save:\n got: %+v\nwant: %+v", form.snippets, before)
	}
}

// TestSnippetDeleteSuccessRemovesOnlyTarget guards the normal path: deleting
// one of two user snippets must persist exactly the remaining one.
func TestSnippetDeleteSuccessRemovesOnlyTarget(t *testing.T) {
	i18n.SetLang("en")
	cfgDir := writeUserSnippets(t, []Snippet{
		{Name: "drop", Command: "echo drop"},
		{Name: "keep", Command: "echo keep"},
	})

	form := NewSnippetForm(NewStyles(80), 80, 24, "server1", "")
	form.cursor = form.userIdx // the "drop" snippet
	form.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if form.mode != snippetDeleteConfirm {
		t.Fatalf("expected delete confirmation, got mode %v", form.mode)
	}
	form.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	if form.err != "" {
		t.Fatalf("unexpected error: %s", form.err)
	}
	if len(form.snippets) != len(builtinSnippets)+1 {
		t.Fatalf("expected %d snippets after delete, got %d", len(builtinSnippets)+1, len(form.snippets))
	}
	if got := form.snippets[form.userIdx]; got.Name != "keep" {
		t.Fatalf("expected remaining user snippet 'keep', got %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(cfgDir, "snippets.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted []Snippet
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 1 || persisted[0].Name != "keep" {
		t.Fatalf("expected only 'keep' on disk, got %+v", persisted)
	}
}

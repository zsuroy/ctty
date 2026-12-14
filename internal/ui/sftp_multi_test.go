package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/i18n"
	"github.com/zsuroy/ctty/internal/sftpconfig"
)

func newMultiSFTPModel(entries []sftpconfig.RemoteEntry) *sftpFormModel {
	m := &sftpFormModel{
		styles:        NewStyles(100),
		width:         100,
		height:        30,
		entries:       entries,
		cwd:           "/data",
		selectedNames: make(map[string]bool),
		layout:        config.SFTPLayoutDual,
	}
	rows := []table.Row{}
	for _, e := range entries {
		rows = append(rows, table.Row{e.Name, "file", "1 KB"})
	}
	cols := []table.Column{{Title: "Name", Width: 20}, {Title: "Type", Width: 10}, {Title: "Size", Width: 8}}
	m.remoteTbl = table.New(table.WithColumns(cols), table.WithRows(rows), table.WithHeight(10))
	m.updateRemoteRows()
	return m
}

func TestSFTPSpaceTogglesSelectionAndMovesCursor(t *testing.T) {
	entries := []sftpconfig.RemoteEntry{
		{Name: "a.txt"}, {Name: "b.txt"}, {Name: "c.txt"},
	}
	m := newMultiSFTPModel(entries)
	m.remoteTbl.SetCursor(0)

	m.toggleSelectRemote()
	if !m.selectedNames["a.txt"] {
		t.Error("Space on first row should select a.txt")
	}
	if m.remoteTbl.Cursor() != 1 {
		t.Errorf("cursor should advance to row 1, got %d", m.remoteTbl.Cursor())
	}

	// Toggle back off.
	m.remoteTbl.SetCursor(0)
	m.toggleSelectRemote()
	if m.selectedNames["a.txt"] {
		t.Error("second Space on same row should deselect")
	}
}

func TestSFTPSelectAllToggle(t *testing.T) {
	entries := []sftpconfig.RemoteEntry{
		{Name: "a.txt"}, {Name: "b.txt"}, {Name: "c.txt"},
	}
	m := newMultiSFTPModel(entries)

	m.selectAllRemote()
	if m.selectedCount() != 3 {
		t.Fatalf("select-all: got %d selected, want 3", m.selectedCount())
	}
	m.selectAllRemote()
	if m.selectedCount() != 0 {
		t.Fatalf("second select-all should clear, got %d", m.selectedCount())
	}
}

func TestSFTPSelectionVisibleInRows(t *testing.T) {
	entries := []sftpconfig.RemoteEntry{{Name: "a.txt"}, {Name: "b.txt"}}
	m := newMultiSFTPModel(entries)
	m.selectedNames["b.txt"] = true
	m.updateRemoteRows()

	rows := m.remoteTbl.Rows()
	if !strings.Contains(rows[1][0], "✓") {
		t.Errorf("selected row should carry a check mark, got %q", rows[1][0])
	}
	if strings.Contains(rows[0][0], "✓") {
		t.Errorf("unselected row should not carry a check mark, got %q", rows[0][0])
	}
}

func TestSFTPBatchDownloadQueuesAllSelected(t *testing.T) {
	entries := []sftpconfig.RemoteEntry{
		{Name: "a.txt"}, {Name: "b.txt"}, {Name: "c.txt"},
	}
	m := newMultiSFTPModel(entries)
	m.selectedNames["a.txt"] = true
	m.selectedNames["c.txt"] = true

	m.startBatchDownload()

	// The first job starts immediately; the rest queue up behind it.
	if m.queue.idx != 0 || len(m.queue.jobs) != 2 {
		t.Fatalf("expected 2 queued jobs at idx 0, got %d jobs idx %d", len(m.queue.jobs), m.queue.idx)
	}
	if m.queue.jobs[0].filename != "a.txt" || m.queue.jobs[1].filename != "c.txt" {
		t.Errorf("wrong queued files: %+v", m.queue.jobs)
	}
	if m.selectedCount() != 0 {
		t.Error("selection should be cleared after queueing batch download")
	}
}

func TestSFTPSelectedEntriesFollowCurrentDir(t *testing.T) {
	entries := []sftpconfig.RemoteEntry{{Name: "a.txt"}, {Name: "b.txt"}}
	m := newMultiSFTPModel(entries)
	m.selectedNames["a.txt"] = true
	m.selectedNames["ghost.txt"] = true // stale selection from another dir

	got := m.selectedRemoteEntries()
	if len(got) != 1 || got[0].Name != "a.txt" {
		t.Fatalf("selected entries should be pruned to current dir, got %+v", got)
	}
}

func TestSFTPBatchDeleteResultUpdatesStatus(t *testing.T) {
	i18n.Init(i18n.LangEN)
	defer i18n.Init(i18n.LangEN)
	m := newMultiSFTPModel([]sftpconfig.RemoteEntry{{Name: "a.txt"}})

	// Exercise the result message path directly (no live SFTP client needed).
	var model tea.Model = m
	updated, _ := model.Update(sftpBatchDeleteResultMsg{total: 5, removed: 4, failed: 1})
	got := updated.(*sftpFormModel).statusMsg
	if !strings.Contains(got, "4") || !strings.Contains(got, "1") {
		t.Errorf("batch delete status should report removed/failed counts, got %q", got)
	}
}

func TestSFTPBatchKeysViaUpdate(t *testing.T) {
	entries := []sftpconfig.RemoteEntry{{Name: "a.txt"}, {Name: "b.txt"}}
	m := newMultiSFTPModel(entries)
	m.remoteTbl.Focus()
	m.mode = sftpBrowse

	// Space selects through the real key-dispath path.
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = res.(*sftpFormModel)
	if m.selectedCount() != 1 {
		t.Fatalf("Space via Update should select one entry, got %d", m.selectedCount())
	}

	// Ctrl+A selects all.
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	m = res.(*sftpFormModel)
	if m.selectedCount() != 2 {
		t.Fatalf("Ctrl+A via Update should select all, got %d", m.selectedCount())
	}

	// D opens the batch-delete confirmation.
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("D")})
	m = res.(*sftpFormModel)
	if m.mode != sftpBatchDeleteConfirm {
		t.Fatalf("D should open batch-delete confirm, got mode %v", m.mode)
	}

	// Esc cancels back to browse without deleting.
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = res.(*sftpFormModel)
	if m.mode != sftpBrowse {
		t.Fatalf("Esc should cancel batch-delete confirm, got mode %v", m.mode)
	}
	if m.selectedCount() != 2 {
		t.Error("Esc should keep the selection for re-selection")
	}
}

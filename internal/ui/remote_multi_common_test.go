package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/ftpclient"
	"github.com/zsuroy/ctty/internal/s3client"
	"github.com/zsuroy/ctty/internal/webdavclient"
)

func testCols() []table.Column {
	return []table.Column{{Title: "Name", Width: 20}, {Title: "Type", Width: 10}, {Title: "Size", Width: 8}}
}

// FTP
func newMultiFTP(entries []ftpclient.RemoteEntry) *ftpFormModel {
	m := &ftpFormModel{styles: NewStyles(100), width: 100, height: 30, entries: entries, cwd: "/data", layout: config.FTPLayoutDual}
	rows := []table.Row{}
	for _, e := range entries {
		rows = append(rows, table.Row{e.Name, "file", "1 KB"})
	}
	m.remoteTbl = table.New(table.WithColumns(testCols()), table.WithRows(rows), table.WithHeight(10))
	m.updateRemoteRows()
	return m
}

func TestFTPMultiSelectAndKeys(t *testing.T) {
	entries := []ftpclient.RemoteEntry{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	m := newMultiFTP(entries)
	m.remoteTbl.Focus()
	m.mode = ftpBrowse

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = res.(*ftpFormModel)
	if m.selection.count() != 1 {
		t.Fatalf("FTP Space should select 1, got %d", m.selection.count())
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	m = res.(*ftpFormModel)
	if m.selection.count() != 3 {
		t.Fatalf("FTP Ctrl+A should select all 3, got %d", m.selection.count())
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("D")})
	m = res.(*ftpFormModel)
	if m.mode != ftpBatchDeleteConfirm {
		t.Fatalf("FTP D should open batch delete confirm, got %v", m.mode)
	}
}

func TestFTPBatchSelectionVisibleAndScoped(t *testing.T) {
	entries := []ftpclient.RemoteEntry{{Name: "a"}, {Name: "b"}}
	m := newMultiFTP(entries)
	m.selection.toggle("b")
	m.updateRemoteRows()
	if !strings.Contains(m.remoteTbl.Rows()[1][0], "✓") {
		t.Error("FTP selected row missing check mark")
	}
	m.selection.toggle("ghost")
	if got := m.selectedRemoteEntries(); len(got) != 1 || got[0].Name != "b" {
		t.Errorf("FTP selection should be scoped to current dir, got %+v", got)
	}
}

// WebDAV
func newMultiWebDAV(entries []webdavclient.RemoteEntry) *webdavFormModel {
	m := &webdavFormModel{styles: NewStyles(100), width: 100, height: 30, entries: entries, cwd: "/data"}
	rows := []table.Row{}
	for _, e := range entries {
		rows = append(rows, table.Row{e.Name, "file", "1 KB"})
	}
	m.remoteTbl = table.New(table.WithColumns(testCols()), table.WithRows(rows), table.WithHeight(10))
	m.updateRemoteRows()
	return m
}

func TestWebDAVMultiSelectAndKeys(t *testing.T) {
	entries := []webdavclient.RemoteEntry{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	m := newMultiWebDAV(entries)
	m.remoteTbl.Focus()
	m.mode = webdavBrowse

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = res.(*webdavFormModel)
	if m.selection.count() != 1 {
		t.Fatalf("WebDAV Space should select 1, got %d", m.selection.count())
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	m = res.(*webdavFormModel)
	if m.selection.count() != 3 {
		t.Fatalf("WebDAV Ctrl+A should select all 3, got %d", m.selection.count())
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("D")})
	m = res.(*webdavFormModel)
	if m.mode != webdavBatchDeleteConfirm {
		t.Fatalf("WebDAV D should open batch delete confirm, got %v", m.mode)
	}
}

// S3
func newMultiS3(entries []s3client.RemoteEntry) *s3FormModel {
	m := &s3FormModel{styles: NewStyles(100), width: 100, height: 30, entries: entries, cwd: "bucket/prefix"}
	rows := []table.Row{}
	for _, e := range entries {
		rows = append(rows, table.Row{e.Name, "file", "1 KB"})
	}
	m.table = table.New(table.WithColumns(testCols()), table.WithRows(rows), table.WithHeight(10))
	m.updateRemoteRows()
	return m
}

func TestS3MultiSelectAndKeys(t *testing.T) {
	entries := []s3client.RemoteEntry{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	m := newMultiS3(entries)
	m.table.Focus()
	m.mode = s3Browse

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = res.(*s3FormModel)
	if m.selection.count() != 1 {
		t.Fatalf("S3 Space should select 1, got %d", m.selection.count())
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	m = res.(*s3FormModel)
	if m.selection.count() != 3 {
		t.Fatalf("S3 Ctrl+A should select all 3, got %d", m.selection.count())
	}
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("D")})
	m = res.(*s3FormModel)
	if m.mode != s3BatchDeleteConfirm {
		t.Fatalf("S3 D should open batch delete confirm, got %v", m.mode)
	}
}

func TestFTPBatchDownloadQueuesAll(t *testing.T) {
	entries := []ftpclient.RemoteEntry{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	m := newMultiFTP(entries)
	m.selection.toggle("a")
	m.selection.toggle("c")
	m.startBatchDownload()
	if len(m.queue.jobs) != 2 || m.queue.jobs[0].filename != "a" || m.queue.jobs[1].filename != "c" {
		t.Fatalf("FTP batch download queue wrong: %+v", m.queue.jobs)
	}
	if m.selection.count() != 0 {
		t.Error("FTP selection should clear after queueing")
	}
}

func TestWebDAVBatchDownloadQueuesAll(t *testing.T) {
	entries := []webdavclient.RemoteEntry{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	m := newMultiWebDAV(entries)
	m.selection.toggle("a")
	m.selection.toggle("c")
	m.startBatchDownload()
	if len(m.queue.jobs) != 2 || m.queue.jobs[0].filename != "a" || m.queue.jobs[1].filename != "c" {
		t.Fatalf("WebDAV batch download queue wrong: %+v", m.queue.jobs)
	}
}

func TestS3BatchDownloadQueuesAll(t *testing.T) {
	entries := []s3client.RemoteEntry{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	m := newMultiS3(entries)
	m.selection.toggle("a")
	m.selection.toggle("c")
	m.startBatchDownload()
	if len(m.queue.jobs) != 2 || m.queue.jobs[0].filename != "a" || m.queue.jobs[1].filename != "c" {
		t.Fatalf("S3 batch download queue wrong: %+v", m.queue.jobs)
	}
}

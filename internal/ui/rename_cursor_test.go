package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/sftpconfig"
)

// Wiring tests for the shared mkdir/rename/password input, which is
// bubbles textinput (same component as the search bar). textinput owns
// the cursor, so these tests assert behaviour through Value()/View()
// and through the rename the model actually performs — there is no
// exported cursor position to read.

// keyMsg builds a single-key KeyMsg, with optional runes for KeyRunes.
func keyMsg(t tea.KeyType, r ...rune) tea.KeyMsg {
	return tea.KeyMsg{Type: t, Runes: r}
}

// The user's exact scenario, wired through the SFTP model: rename a.bin,
// move left into the middle, type, and confirm the edit lands mid-name
// instead of at the end.
func TestSFTPRenameCursorEdit(t *testing.T) {
	m := newSFTPManageTestForm(t)
	m.remoteTbl.SetCursor(1) // directories sort first; a.bin is second

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	fm := updated.(*sftpFormModel)
	if fm.mode != sftpRenameInput || fm.lineInput.Value() != "a.bin" {
		t.Fatalf("mode=%v input=%q, want rename/a.bin", fm.mode, fm.lineInput.Value())
	}
	send := func(k tea.KeyMsg) {
		updated, _ = fm.Update(k)
		fm = updated.(*sftpFormModel)
	}
	send(keyMsg(tea.KeyLeft))
	send(keyMsg(tea.KeyLeft))
	send(keyMsg(tea.KeyLeft))
	send(keyMsg(tea.KeyRunes, 'X'))
	if fm.lineInput.Value() != "a.Xbin" {
		t.Fatalf("after 3x left + X: input=%q, want a.Xbin", fm.lineInput.Value())
	}
	send(keyMsg(tea.KeyBackspace))
	if fm.lineInput.Value() != "a.bin" {
		t.Fatalf("after backspace: input=%q, want a.bin", fm.lineInput.Value())
	}
	// The rendered line shows the prompt and the value.
	if view := fm.renderInputLine(); !strings.Contains(view, "a.bin") {
		t.Fatalf("rendered input line %q, want value a.bin", view)
	}
	// And the fix reaches the other browser that dispatches on msg.Type:
	// WebDAV rename must move the cursor the same way.
	mw := newWebDAVManageTestForm(t)
	updatedW, _ := mw.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	fw := updatedW.(*webdavFormModel)
	if fw.mode != webdavRenameInput || fw.lineInput.Value() != "data.txt" {
		t.Fatalf("webdav mode=%v input=%q, want rename/data.txt", fw.mode, fw.lineInput.Value())
	}
	updatedW, _ = fw.Update(keyMsg(tea.KeyLeft))
	fw = updatedW.(*webdavFormModel)
	updatedW, _ = fw.Update(keyMsg(tea.KeyRunes, 'Y'))
	fw = updatedW.(*webdavFormModel)
	if fw.lineInput.Value() != "data.txYt" {
		t.Fatalf("webdav after left + Y: input=%q, want data.txYt", fw.lineInput.Value())
	}
}

// The same scenario end to end on the local side: the edited mid-name
// must be the name the rename actually writes.
func TestSFTPLocalRenameCursorEdit(t *testing.T) {
	m := newSFTPManageTestForm(t)
	if err := os.WriteFile(filepath.Join(m.localCwd, "a.bin"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	m.refreshLocal()
	m.updateLocalRows()
	m.setFocusLocal(true)

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	fm := updated.(*sftpFormModel)
	if fm.mode != sftpRenameInput || !fm.localOp || fm.lineInput.Value() != "a.bin" {
		t.Fatalf("mode=%v localOp=%v input=%q, want local rename/a.bin", fm.mode, fm.localOp, fm.lineInput.Value())
	}
	send := func(k tea.KeyMsg) {
		updated, _ = fm.Update(k)
		fm = updated.(*sftpFormModel)
	}
	send(keyMsg(tea.KeyLeft))
	send(keyMsg(tea.KeyLeft))
	send(keyMsg(tea.KeyLeft))
	send(keyMsg(tea.KeyRunes, 'X'))
	send(keyMsg(tea.KeyEnter))
	if _, err := os.Stat(filepath.Join(m.localCwd, "a.Xbin")); err != nil {
		t.Fatalf("a.Xbin not created: %v (status %q)", err, fm.statusMsg)
	}
}

// Password entry still masks with '*' per display column, so a CJK
// password no longer renders longer than it is.
func TestSFTPPasswordInputMasked(t *testing.T) {
	m := newSFTPManageTestForm(t)
	updated, _ := m.Update(sftpPasswordPromptMsg{})
	fm := updated.(*sftpFormModel)
	if fm.mode != sftpPasswordInput {
		t.Fatalf("mode=%v, want password input", fm.mode)
	}
	fm = typeSFTPRunes(t, fm, "密码")
	if fm.lineInput.Value() != "密码" {
		t.Fatalf("password value=%q, want 密码", fm.lineInput.Value())
	}
	view := fm.View()
	if strings.Contains(view, "密码") {
		t.Fatalf("password view %q leaks the password", view)
	}
	if !strings.Contains(view, "****") {
		t.Fatalf("password view %q, want 4-char mask", view)
	}
}

// TestSFTPRemoteFirstRowAfterListShrink: Tab 到远端后第一条记录不显示。
// 根因是 bubbles table 的 SetCursor/SetRows 只重绘行，不碰 viewport.YOffset：
// 远端列表滚到底（YOffset=1）后换到一个稍短的目录，光标被 clamp 回 0，但
// 旧的 YOffset 还在，第一行就被顶出可视区，Tab 来回也不会修，要按下一上才
// 恢复。修法：clamp 用 GotoTop（会清 YOffset），换行后 syncTableViewport。
func TestSFTPRemoteFirstRowAfterListShrink(t *testing.T) {
	m := newSFTPManageTestForm(t)
	m.entries = nil
	for i := 0; i < 25; i++ {
		m.entries = append(m.entries, sftpconfig.RemoteEntry{Name: fmt.Sprintf("file%02d.txt", i), Size: 10})
	}
	m.sortEntries()
	m.updateRemoteRows()
	m.remoteTbl.SetCursor(0)
	upd := tea.Model(m)
	for i := 0; i < 24; i++ {
		upd, _ = upd.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m = upd.(*sftpFormModel)
	if m.remoteTbl.Cursor() != 24 {
		t.Fatalf("want remote cursor 24 after scrolling down, got %d", m.remoteTbl.Cursor())
	}
	// 换到一个稍短的目录（25 -> 20 条），光标越界被 clamp 回 0。
	entries20 := make([]sftpconfig.RemoteEntry, 0, 20)
	for i := 0; i < 20; i++ {
		entries20 = append(entries20, sftpconfig.RemoteEntry{Name: fmt.Sprintf("sub%02d.txt", i), Size: 1})
	}
	upd, _ = m.Update(sftpEntriesMsg{entries: entries20, cwd: "/small"})
	m = upd.(*sftpFormModel)
	if m.remoteTbl.Cursor() != 0 {
		t.Fatalf("want remote cursor 0 after shrink, got %d", m.remoteTbl.Cursor())
	}
	if !strings.Contains(m.remoteTbl.View(), "sub00.txt") {
		t.Fatalf("first remote row sub00.txt missing after list shrink:\n%s", m.remoteTbl.View())
	}
	// Tab 来回不应该再把它顶出去。
	upd, _ = upd.Update(tea.KeyMsg{Type: tea.KeyTab})
	upd, _ = upd.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = upd.(*sftpFormModel)
	if !strings.Contains(m.remoteTbl.View(), "sub00.txt") {
		t.Fatalf("first remote row sub00.txt missing after Tab Tab:\n%s", m.remoteTbl.View())
	}
}

// 同上，但光标没越界（滚到底又往回挪了几行，仍在新列表范围内）：
// 换行后第一行同样不能丢，光标位置要保持。
func TestSFTPRemoteFirstRowAfterListShrinkInRange(t *testing.T) {
	m := newSFTPManageTestForm(t)
	m.entries = nil
	for i := 0; i < 25; i++ {
		m.entries = append(m.entries, sftpconfig.RemoteEntry{Name: fmt.Sprintf("file%02d.txt", i), Size: 10})
	}
	m.sortEntries()
	m.updateRemoteRows()
	m.remoteTbl.SetCursor(0)
	upd := tea.Model(m)
	for i := 0; i < 24; i++ {
		upd, _ = upd.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	for i := 0; i < 14; i++ {
		upd, _ = upd.Update(tea.KeyMsg{Type: tea.KeyUp})
	}
	m = upd.(*sftpFormModel)
	if m.remoteTbl.Cursor() != 10 {
		t.Fatalf("want remote cursor 10, got %d", m.remoteTbl.Cursor())
	}
	entries20 := make([]sftpconfig.RemoteEntry, 0, 20)
	for i := 0; i < 20; i++ {
		entries20 = append(entries20, sftpconfig.RemoteEntry{Name: fmt.Sprintf("sub%02d.txt", i), Size: 1})
	}
	upd, _ = m.Update(sftpEntriesMsg{entries: entries20, cwd: "/small"})
	m = upd.(*sftpFormModel)
	if m.remoteTbl.Cursor() != 10 {
		t.Fatalf("want remote cursor kept at 10 after shrink, got %d", m.remoteTbl.Cursor())
	}
	if !strings.Contains(m.remoteTbl.View(), "sub00.txt") {
		t.Fatalf("first remote row sub00.txt missing after list shrink:\n%s", m.remoteTbl.View())
	}
}

// TestSFTPTableHeightStableAcrossToast: 状态提示条出现/消失时表格高度不能变。
// 之前 paneTableHeight 只在 toast/输入行/加载中时多扣一行，toast 只有 3 秒且
// 过期不触发重绘，于是下一次按键重绘时表格突然长出一行（页末多出一行记录），
// 看着像渲染毛刺。现在 extras 行常年预留，表格高度不再跟着 toast 跳。
func TestSFTPTableHeightStableAcrossToast(t *testing.T) {
	m := newSFTPManageTestForm(t)
	m.entries = nil
	for i := 0; i < 25; i++ {
		m.entries = append(m.entries, sftpconfig.RemoteEntry{Name: fmt.Sprintf("file%02d.txt", i), Size: 10})
	}
	m.sortEntries()
	m.updateRemoteRows()
	m.remoteTbl.SetCursor(0)
	visible := func(mm *sftpFormModel) int {
		v := mm.View()
		n := 0
		for _, e := range mm.entries {
			if strings.Contains(v, e.Name) {
				n++
			}
		}
		return n
	}
	plain := visible(m)
	if plain == 0 {
		t.Fatalf("no remote rows visible without toast")
	}
	m.setStatus("上传成功")
	_ = m.View()
	if got := visible(m); got != plain {
		t.Fatalf("toast active: visible remote rows %d, want %d (table height must not change)", got, plain)
	}
	// toast 过期，下一次按键重绘也不得多出一行。
	m.statusExpiry = time.Now().Add(-time.Second)
	upd, _ := tea.Model(m).Update(tea.KeyMsg{Type: tea.KeyDown})
	mm := upd.(*sftpFormModel)
	_ = mm.View()
	upd, _ = upd.Update(tea.KeyMsg{Type: tea.KeyUp})
	mm = upd.(*sftpFormModel)
	_ = mm.View()
	if got := visible(mm); got != plain {
		t.Fatalf("toast expired + down+up: visible remote rows %d, want %d", got, plain)
	}
}

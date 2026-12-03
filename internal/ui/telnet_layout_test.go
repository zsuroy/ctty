package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/i18n"
	"github.com/zsuroy/ctty/internal/telnetconfig"
)

// TestTelnetAddFormHelpFitsNarrowTerminals guards the two-line help footer.
// Each hint lives in its own key (no hard newlines) and is fitted to the
// available width, so a long sentence never wraps and steals form rows.
func TestTelnetAddFormHelpFitsNarrowTerminals(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		i18n.SetLang(lang)
		for _, w := range []int{40, 60, 80, 100} {
			innerW := w - 8 // conservative: box width minus container frame
			if innerW < 10 {
				innerW = 10
			}
			for _, key := range []string{"telnet.help_add", "telnet.cred_hint"} {
				text := i18n.T(key)
				if text == key {
					t.Errorf("lang=%s width=%d: missing i18n key %q", lang, w, key)
					continue
				}
				if strings.Contains(text, "\n") {
					t.Errorf("lang=%s width=%d: %s has a hard newline; keep hints in separate keys", lang, w, key)
				}
				fitted := fitHelpLine(text, innerW)
				if strings.Contains(fitted, "\n") {
					t.Errorf("lang=%s width=%d: %s wrapped: %q", lang, w, key, fitted)
				}
				if got := ansi.StringWidth(fitted); got > innerW {
					t.Errorf("lang=%s width=%d: %s fitted width %d > %d", lang, w, key, got, innerW)
				}
			}
			form := newTelnetAddForm(NewStyles(w), w, 14, nil)
			if out := form.View(); out == "" {
				t.Errorf("lang=%s width=%d: empty View", lang, w)
			}
		}
	}
	i18n.SetLang("en")
}

func newTestTelnetForm(width, height int, hosts []telnetconfig.TelnetHost) *telnetFormModel {
	m := NewTelnetForm(NewStyles(width), width, height)
	m.hosts = hosts
	m.filtered = hosts
	m.buildTable()
	return m
}

func TestTelnetTableDoesNotDuplicatePortInHost(t *testing.T) {
	i18n.SetLang("en")
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{
		{Name: "telehack", Host: "telehack.com", Port: 23, Tags: []string{"lab"}},
	})
	rows := m.table.Rows()
	if len(rows) == 0 {
		t.Fatal("expected a row")
	}
	row := rows[0]
	if len(row) < 3 {
		t.Fatalf("columns=%d, want at least name/host/port", len(row))
	}
	if strings.Contains(row[1], ":23") || strings.Contains(row[1], ":") {
		t.Fatalf("host column %q should be the hostname only; port is its own column", row[1])
	}
	if row[1] != "telehack.com" {
		t.Fatalf("host = %q, want telehack.com", row[1])
	}
	if row[2] != "23" {
		t.Fatalf("port = %q, want 23", row[2])
	}
}

func TestTelnetListFitsTerminalWidth(t *testing.T) {
	i18n.SetLang("en")
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{
		{Name: "core-sw", Host: "192.168.1.1", Port: 23},
	})
	for i, line := range strings.Split(m.View(), "\n") {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("line %d width %d exceeds 80: %q", i, ansi.StringWidth(line), line)
		}
	}
}

func boxTopWidth(line, left, right string) int {
	plain := ansi.Strip(line)
	i := strings.Index(plain, left)
	j := strings.LastIndex(plain, right)
	if i < 0 || j < i {
		return 0
	}
	return ansi.StringWidth(plain[i : j+len(right)])
}

func TestTelnetSearchBarMatchesTableWidth(t *testing.T) {
	i18n.SetLang("zh")
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{
		{Name: "telehack", Host: "telehack.com", Port: 23, Tags: []string{"dev"}},
	})
	view := m.View()
	searchW, tableW := 0, 0
	for _, line := range strings.Split(view, "\n") {
		if searchW == 0 {
			searchW = boxTopWidth(line, "╭", "╮")
		}
		if tableW == 0 {
			tableW = boxTopWidth(line, "┌", "┐")
		}
	}
	if searchW == 0 || tableW == 0 {
		t.Fatalf("missing search or table border (search=%d table=%d)\n%s", searchW, tableW, view)
	}
	if searchW != tableW {
		t.Fatalf("search bar width %d != table width %d\n%s", searchW, tableW, view)
	}
}

func TestTelnetListRendersColoredTags(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	i18n.SetLang("en")
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{
		{Name: "telehack", Host: "telehack.com", Port: 23, Tags: []string{"dev"}},
	})
	view := m.View()
	if !strings.Contains(view, "#dev") {
		t.Fatalf("list missing tag text:\n%s", view)
	}
	colored := FormatColoredTag("dev")
	if colored == "#dev" {
		t.Fatal("expected color codes for tag 'dev' under TrueColor")
	}
	if !strings.Contains(view, colored) {
		t.Fatalf("list tags should use the same colors as the SSH host list, got:\n%s", view)
	}
}

func TestTelnetDeleteIsPureModal(t *testing.T) {
	i18n.SetLang("en")
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{
		{Name: "dockerview", Host: "10.0.0.2", Port: 23},
	})
	m.mode = telnetDeleteConfirm
	m.deleteIndex = 0
	view := m.View()
	if !strings.Contains(view, "dockerview") {
		t.Fatalf("device name missing:\n%s", view)
	}
	if !strings.Contains(strings.ToLower(view), "delete") {
		t.Fatalf("confirm prompt missing:\n%s", view)
	}
	// The underlying list must not leak through the modal.
	if strings.Contains(view, "Telnet Connections") {
		t.Fatalf("list chrome visible during delete confirm:\n%s", view)
	}
}

func roundedTopBorderWidth(view string) int {
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "╭") {
			return ansi.StringWidth(line)
		}
	}
	return 0
}

func promptColumn(line string) int {
	plain := ansi.Strip(line)
	i := strings.Index(plain, ">")
	if i < 0 {
		return -1
	}
	return ansi.StringWidth(plain[:i])
}

func TestTelnetEditFormPromptsAlignInChinese(t *testing.T) {
	i18n.SetLang("zh")
	host := telnetconfig.TelnetHost{Name: "telehack", Host: "telehack.com", Port: 23}
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{host})
	m.addForm = newTelnetAddForm(m.styles, 80, 24, &host)
	m.mode = telnetEdit

	var cols []int
	for _, line := range strings.Split(m.View(), "\n") {
		if col := promptColumn(line); col >= 0 {
			cols = append(cols, col)
		}
	}
	if len(cols) < 4 {
		t.Fatalf("expected 4 field prompts, got %d\n%s", len(cols), m.View())
	}
	for i := 1; i < len(cols); i++ {
		if cols[i] != cols[0] {
			t.Fatalf("prompt columns not aligned: %v\n%s", cols, m.View())
		}
	}
}

func TestTelnetEditFormBorderTracksWidth(t *testing.T) {
	i18n.SetLang("zh")
	host := telnetconfig.TelnetHost{Name: "core-sw", Host: "192.168.1.1", Port: 23}
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{host})
	m.addForm = newTelnetAddForm(m.styles, 80, 24, &host)
	m.mode = telnetEdit

	narrowView := m.View()
	narrow := roundedTopBorderWidth(narrowView)
	if narrow == 0 {
		t.Fatal("edit form is missing a rounded top border")
	}
	for i, line := range strings.Split(narrowView, "\n") {
		if w := ansi.StringWidth(line); w > 80 {
			t.Errorf("80-col line %d width %d exceeds 80: %q", i, w, line)
		}
	}

	res, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	m = res.(*telnetFormModel)
	view := m.View()
	wide := roundedTopBorderWidth(view)
	if wide <= narrow {
		t.Fatalf("edit border did not grow on resize: 80-col=%d 140-col=%d\n%s", narrow, wide, view)
	}
	if wide < 136 {
		t.Fatalf("edit border width %d should fill a 140-col terminal, got:\n%s", wide, view)
	}
	for i, line := range strings.Split(view, "\n") {
		if w := ansi.StringWidth(line); w > 140 {
			t.Errorf("line %d width %d exceeds 140: %q", i, w, line)
		}
	}
}

func TestTelnetAddFormCtrlSSavesFromAnyField(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	// Ctrl+S really submits, and submit touches the credential vault. Keep
	// both the config and the vault inside the temp dir.
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)
	i18n.SetLang("en")

	m := newTestTelnetForm(80, 24, nil)
	m.addForm = newTelnetAddForm(m.styles, 80, 24, nil)
	m.mode = telnetAdd
	m.addForm.nameVal = "lab-sw"
	m.addForm.hostVal = "10.0.0.1"

	view := m.View()
	if !strings.Contains(view, "Ctrl+S") {
		t.Fatalf("help should mention Ctrl+S:\n%s", view)
	}

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m = res.(*telnetFormModel)
	if m.mode != telnetList {
		t.Fatalf("mode = %v, want list after Ctrl+S save", m.mode)
	}
	if m.addForm != nil {
		t.Fatal("add form should close after Ctrl+S save")
	}
}

func TestTelnetListClearsPreviousFrameOnResize(t *testing.T) {
	i18n.SetLang("zh")
	m := newTestTelnetForm(120, 40, []telnetconfig.TelnetHost{
		{Name: "doom", Host: "doom.w-graj.net", Port: 666},
		{Name: "telehack", Host: "telehack.com", Port: 23, Tags: []string{"dev"}},
	})
	_ = m.View()

	res, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m = res.(*telnetFormModel)
	view := m.View()
	lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
	if len(lines) < 18 {
		t.Fatalf("view has %d lines, want 18 to overwrite the previous taller frame\n%s", len(lines), view)
	}
	for i, line := range lines {
		w := ansi.StringWidth(line)
		if w > 60 {
			t.Errorf("line %d width %d exceeds 60 (wraps and smears):\n%q", i, w, ansi.Strip(line))
		}
		// Standard terminals pad rows to the full width; on compensation
		// terminals rows are trimmed and carry an explicit EraseLineRight,
		// which clears the tail just as well. Either way the row must cover
		// the previous frame completely.
		if i < 18 && w < 60 && !strings.HasSuffix(line, eraseLineRight) {
			t.Errorf("line %d width %d < 60 (won't clear leftover cells):\n%q", i, w, ansi.Strip(line))
		}
	}
}

func TestTelnetInfoView(t *testing.T) {
	i18n.SetLang("zh")
	host := telnetconfig.TelnetHost{
		Name: "router1",
		Host: "192.168.1.1",
		Port: 23,
		Tags: []string{"core", "cisco"},
	}
	m := newTestTelnetForm(80, 24, []telnetconfig.TelnetHost{host})
	m.mode = telnetInfo
	m.infoIndex = 0

	view := m.renderInfo()
	if !strings.Contains(view, "╭") || !strings.Contains(view, "╰") {
		t.Errorf("expected rounded border corners in telnet info view")
	}
	if !strings.Contains(view, "router1") {
		t.Errorf("missing host name in telnet info view")
	}
	if !strings.Contains(view, "192.168.1.1") {
		t.Errorf("missing host address in telnet info view")
	}
	if !strings.Contains(view, "23") {
		t.Errorf("missing port in telnet info view")
	}
	lines := strings.Split(view, "\n")
	if len(lines) > 24 {
		t.Errorf("expected view lines <= 24, got %d", len(lines))
	}

	// Test key exits: esc, q, i
	for _, key := range []string{"esc", "q", "i"} {
		m.mode = telnetInfo
		m.infoIndex = 0
		var keyMsg tea.KeyMsg
		if key == "esc" {
			keyMsg = tea.KeyMsg{Type: tea.KeyEsc}
		} else {
			keyMsg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
		}
		updated, _ := m.handleInfoKeys(keyMsg)
		um := updated.(*telnetFormModel)
		if um.mode != telnetList {
			t.Errorf("key %s did not return to telnetList", key)
		}
	}
}

func TestTelnetAddFormEnterSavesFromConfirmField(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Windows resolves the config dir from %APPDATA%, not XDG_CONFIG_HOME.
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	// The submit path now writes the credential vault; drop the cached
	// singleton so it resolves to the temp dir above, not the real config.
	credential.ResetStoreForTest()
	t.Cleanup(credential.ResetStoreForTest)
	i18n.SetLang("en")

	m := newTestTelnetForm(80, 24, nil)
	m.addForm = newTelnetAddForm(m.styles, 80, 24, nil)
	m.mode = telnetAdd
	initCmd := m.addForm.Init()
	if initCmd != nil {
		_ = initCmd()
	}

	// Simulate typing in name field
	for _, r := range "myroutertest" {
		m.addForm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	// Enter → advance to host
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)

	// Type host
	for _, r := range "10.0.0.1" {
		m.addForm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	// Enter → advance to port
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)

	// Enter → advance to user, then password (both optional)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)

	// Enter → advance to tags (port empty is OK)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)

	// Enter → advance to mode, then to confirm
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)

	// Check we are now on confirm field
	if m.addForm == nil {
		t.Fatal("addForm should still be open")
	}
	focused := m.addForm.form.GetFocusedField()
	if focused == nil || focused.GetKey() != "confirm" {
		key := "<nil>"
		if focused != nil {
			key = focused.GetKey()
		}
		t.Fatalf("expected focus on confirm, got %q", key)
	}

	// Enter on confirm → should save
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = res.(*telnetFormModel)

	if m.mode != telnetList {
		t.Fatalf("mode = %v, want list after confirm Enter save", m.mode)
	}
	if m.addForm != nil {
		t.Fatal("addForm should be nil after save")
	}
	if len(m.hosts) == 0 {
		t.Fatal("expected at least one host after save")
	}
}

// TestTelnetListFitsHeightAndKeepsTitle guards the list frame's height
// budget: renderTable spends table.Height() on data rows and draws a
// two-line header on top, and the old budget charged that header only
// once, so a full table made the frame 1-2 rows taller than the terminal
// and the title (and tabs) scrolled off the top — on the Win10 cmd.exe
// screenshots the Telnet page appeared to have no title at all. A full
// list must fit exactly within the terminal height, title on line one.
func TestTelnetListFitsHeightAndKeepsTitle(t *testing.T) {
	i18n.SetLang("en")
	hosts := make([]telnetconfig.TelnetHost, 0, 40)
	for i := 0; i < 40; i++ {
		hosts = append(hosts, telnetconfig.TelnetHost{
			Name: "dev", Host: "192.168.1.1", Port: 23,
		})
	}
	for _, height := range []int{30, 24, 21, 20, 19, 18, 16} {
		m := newTestTelnetForm(100, height, hosts)
		view := m.View()
		lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
		if len(lines) > height {
			t.Errorf("height=%d: frame has %d lines, exceeds the terminal\n%s", height, len(lines), view)
		}
		if !strings.Contains(ansi.Strip(lines[0]), i18n.T("telnet.title")) && !strings.Contains(view, i18n.T("telnet.title")) {
			t.Errorf("height=%d: title %q missing from frame\n%s", height, i18n.T("telnet.title"), view)
		}
		// The frame must also be exactly the budgeted size going in:
		// title + tabs/search/header/help overhead plus the table's data
		// rows may not exceed the height (fillTerminal only pads).
		if got := len(strings.Split(m.renderList(), "\n")); got > height {
			t.Errorf("height=%d: renderList has %d lines before canvas padding", height, got)
		}
	}
}

func TestTelnetListShowsAllSavedHosts(t *testing.T) {
	i18n.SetLang("en")
	hosts := []telnetconfig.TelnetHost{
		{Name: "doom", Host: "doom.w-graj.net", Port: 666},
		{Name: "myrouter", Host: "10.0.0.1", Port: 23, Tags: []string{"lab", "cisco"}},
		{Name: "telehack", Host: "telehack.com", Port: 23, Tags: []string{"#dev"}},
	}
	m := newTestTelnetForm(80, 24, hosts)
	out := m.View()
	for _, h := range hosts {
		if !strings.Contains(out, h.Name) {
			t.Errorf("telnet list at 80x24 is missing %q", h.Name)
		}
	}
}

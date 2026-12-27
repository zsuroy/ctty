package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/zsuroy/ctty/internal/ftpclient"
	"github.com/zsuroy/ctty/internal/i18n"
)

func TestSortRemoteEntriesModes(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	type item struct {
		name string
		dir  bool
		size int64
		mod  time.Time
	}
	makeItems := func() []item {
		return []item{
			{name: "zeta.log", size: 10, mod: t0.Add(time.Hour)},
			{name: "Alpha.log", size: 100, mod: t0},
			{name: "logs", dir: true},
			{name: "beta.log", size: 50, mod: t0.Add(2 * time.Hour)},
		}
	}
	ordered := func(mode remoteSortMode) []string {
		items := makeItems()
		sortRemoteEntries(items, mode,
			func(e item) bool { return e.dir },
			func(e item) string { return e.name },
			func(e item) int64 { return e.size },
			func(e item) time.Time { return e.mod })
		names := make([]string, 0, len(items))
		for _, e := range items {
			names = append(names, e.name)
		}
		return names
	}

	cases := []struct {
		mode remoteSortMode
		want string
	}{
		{remoteSortName, "logs,Alpha.log,beta.log,zeta.log"},
		{remoteSortModified, "logs,beta.log,zeta.log,Alpha.log"},
		{remoteSortSize, "logs,Alpha.log,beta.log,zeta.log"},
	}
	for _, tc := range cases {
		got := strings.Join(ordered(tc.mode), ",")
		if got != tc.want {
			t.Errorf("mode %d: got %q, want %q", tc.mode, got, tc.want)
		}
	}
}

func TestRemoteSortKeySwitchesMode(t *testing.T) {
	i18n.Init(i18n.LangEN)
	defer i18n.Init(i18n.LangEN)

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := &ftpFormModel{
		width:     120,
		remoteTbl: table.New(table.WithHeight(10)),
		sortMode:  remoteSortName,
		entries: []ftpclient.RemoteEntry{
			{Name: "big.bin", Size: 100, ModTime: t0},
			{Name: "small.bin", Size: 10, ModTime: t0.Add(time.Hour)},
		},
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	got := updated.(*ftpFormModel)
	if got.sortMode != remoteSortModified {
		t.Fatalf("s did not switch to modified sort: mode=%d", got.sortMode)
	}
	if got.entries[0].Name != "small.bin" {
		t.Errorf("newest file should be first after s: got %q", got.entries[0].Name)
	}
	if !strings.Contains(got.statusMsg, "Remote sort") {
		t.Errorf("status should announce the new mode, got %q", got.statusMsg)
	}
}

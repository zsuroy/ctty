package ui

import (
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
)

// The SSH host list can be searched by port, user, proxy and other connection
// fields, but the per-protocol site lists only matched a subset of their own
// fields. These tests pin down that every site list searches all of the
// identifying fields a user would reasonably look for.

func TestTelnetSearchMatchesPortAndUser(t *testing.T) {
	hosts := []telnetconfig.TelnetHost{
		{Name: "switch-a", Host: "10.0.0.1", Port: 2323, User: "admin", Tags: []string{"lab"}},
		{Name: "router-b", Host: "10.0.0.2", Port: 23, User: "root", Tags: []string{"prod"}},
	}
	newModel := func(q string) *telnetFormModel {
		ti := textinput.New()
		ti.SetValue(q)
		return &telnetFormModel{hosts: hosts, searchInput: ti}
	}

	cases := []struct {
		query string
		want  string
	}{
		{"2323", "switch-a"},
		{"admin", "switch-a"},
		{"root", "router-b"},
		{"prod", "router-b"},
	}
	for _, tc := range cases {
		m := newModel(tc.query)
		m.filterHosts()
		if len(m.filtered) != 1 || m.filtered[0].Name != tc.want {
			t.Errorf("query %q: got %d results, want only %q", tc.query, len(m.filtered), tc.want)
		}
	}
}

func TestSerialSearchMatchesBaudAndParity(t *testing.T) {
	devices := []serialconfig.SerialDevice{
		{Name: "console-a", Device: "/dev/ttyUSB0", BaudRate: 115200, Parity: "even", FlowControl: "hardware"},
		{Name: "console-b", Device: "COM3", BaudRate: 9600, Parity: "none", FlowControl: "none"},
	}
	newModel := func(q string) *serialFormModel {
		ti := textinput.New()
		ti.SetValue(q)
		return &serialFormModel{devices: devices, searchInput: ti}
	}

	cases := []struct {
		query string
		want  string
	}{
		{"115200", "console-a"},
		{"even", "console-a"},
		{"hardware", "console-a"},
		{"9600", "console-b"},
		{"COM3", "console-b"},
	}
	for _, tc := range cases {
		m := newModel(tc.query)
		m.filterDevices()
		if len(m.filteredDevices) != 1 || m.filteredDevices[0].Name != tc.want {
			t.Errorf("query %q: got %d results, want only %q", tc.query, len(m.filteredDevices), tc.want)
		}
	}
}

func TestFTPSiteSearchMatchesPort(t *testing.T) {
	sites := []ftpconfig.FTPSite{
		{Name: "nas", Host: "nas.local", Port: 2121, User: "ftpuser", Tags: []string{"home"}},
		{Name: "old", Host: "old.local", Port: 21, User: "anon", Tags: []string{"archive"}},
	}
	newModel := func(q string) *ftpSitesModel {
		ti := textinput.New()
		ti.SetValue(q)
		return &ftpSitesModel{sites: sites, searchInput: ti}
	}

	cases := []struct {
		query string
		want  string
	}{
		{"2121", "nas"},
		{"ftpuser", "nas"},
		{"archive", "old"},
	}
	for _, tc := range cases {
		m := newModel(tc.query)
		m.applyFilter()
		if len(m.filtered) != 1 || m.filtered[0].Name != tc.want {
			t.Errorf("query %q: got %d results, want only %q", tc.query, len(m.filtered), tc.want)
		}
	}
}

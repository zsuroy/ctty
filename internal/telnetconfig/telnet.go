// Package telnetconfig stores saved telnet device configurations.
//
// Telnet targets are lab equipment, console servers, and legacy network
// gear that expose a cleartext RFC 854 telnet service. Saved hosts live
// alongside ctty's other config files at ~/.config/ctty/telnet.json
// with 0600 permissions.
package telnetconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/zsuroy/ctty/internal/config"
)

// DefaultPort is the RFC 854 telnet port.
const DefaultPort = 23

// TelnetHost represents a saved telnet connection configuration.
type TelnetHost struct {
	Name string   `json:"name"`           // User-friendly alias, e.g. "core-sw console"
	Host string   `json:"host"`           // Address, e.g. 192.168.1.1 or console01.lab.local
	Port int      `json:"port"`           // Defaults to 23
	User string   `json:"user,omitempty"` // Login name sent at login prompts; empty for password-only devices
	Tags []string `json:"tags,omitempty"` // Optional organizational tags
	Mode string   `json:"mode,omitempty"` // Connect mode: inherit (follow settings), assistant or raw
}

// Config is the on-disk JSON structure for saved telnet hosts.
type Config struct {
	Hosts []TelnetHost `json:"hosts"`
}

// getConfigPath returns the path to the telnet config file.
func getConfigPath() (string, error) {
	dir, err := config.GetcttyConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "telnet.json"), nil
}

// getConfigDir returns the directory containing the telnet config.
func getConfigDir() (string, error) {
	p, err := getConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Dir(p), nil
}

// Load reads saved telnet hosts from disk. Returns an empty list if the
// file does not exist (not an error).
func Load() ([]TelnetHost, error) {
	path, err := getConfigPath()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []TelnetHost{}, nil
	}
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing telnet config: %w", err)
	}
	for i := range cfg.Hosts {
		cfg.Hosts[i].normalize()
	}
	return cfg.Hosts, nil
}

// Save writes telnet hosts to disk atomically, creating the directory if needed.
func Save(hosts []TelnetHost) error {
	dir, err := getConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating ctty config directory: %w", err)
	}

	path, err := getConfigPath()
	if err != nil {
		return err
	}

	sorted := make([]TelnetHost, len(hosts))
	copy(sorted, hosts)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for i := range sorted {
		sorted[i].normalize()
	}

	data, err := json.MarshalIndent(Config{Hosts: sorted}, "", "  ")
	if err != nil {
		return err
	}

	return config.AtomicWriteFile(path, data, 0600)
}

// Add appends a new telnet host and saves.
func Add(host TelnetHost) error {
	host.normalize()
	if host.Name == "" || host.Host == "" {
		return errors.New("telnet host name and address are required")
	}
	hosts, err := Load()
	if err != nil {
		// Load only errors on a genuinely unreadable/corrupt file (a missing
		// file is an empty list). Continuing with hosts=nil would save a
		// fresh one-host list and silently destroy every saved host, so fail
		// closed and leave the file untouched for the user to recover.
		return fmt.Errorf("load telnet hosts before add: %w", err)
	}
	for _, h := range hosts {
		if h.Name == host.Name {
			return fmt.Errorf("a telnet host named %q already exists", host.Name)
		}
	}
	hosts = append(hosts, host)
	return Save(hosts)
}

// Update replaces the saved host identified by oldName and saves.
func Update(oldName string, host TelnetHost) error {
	host.normalize()
	hosts, err := Load()
	if err != nil {
		return err
	}
	idx := -1
	for i, h := range hosts {
		if h.Name == oldName {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("no saved telnet host named %q", oldName)
	}
	// Renaming onto another existing name is rejected.
	for i, h := range hosts {
		if i != idx && h.Name == host.Name {
			return fmt.Errorf("a telnet host named %q already exists", host.Name)
		}
	}
	hosts[idx] = host
	return Save(hosts)
}

// Delete removes a saved telnet host by name and saves.
func Delete(name string) error {
	hosts, err := Load()
	if err != nil {
		return err
	}
	out := hosts[:0]
	found := false
	for _, h := range hosts {
		if h.Name == name {
			found = true
			continue
		}
		out = append(out, h)
	}
	if !found {
		return fmt.Errorf("no saved telnet host named %q", name)
	}
	return Save(out)
}

// Find returns the saved host with the given name.
func Find(name string) (TelnetHost, bool) {
	hosts, err := Load()
	if err != nil {
		return TelnetHost{}, false
	}
	for _, h := range hosts {
		if h.Name == name {
			return h, true
		}
	}
	return TelnetHost{}, false
}

// DefaultHost returns sensible defaults for a new telnet connection.
func DefaultHost() TelnetHost {
	return TelnetHost{Port: DefaultPort}
}

// normalize applies defaults and trims whitespace in place. A host
// value carrying a ":port" suffix (e.g. pasted "10.0.0.5:2001") is
// split; bare IPv6 literals are left intact and bracketed IPv6 literals
// ("[::1]", "[::1]:2001") are unwrapped to the bare address.
func (h *TelnetHost) normalize() {
	h.Name = strings.TrimSpace(h.Name)
	h.Host = strings.TrimSpace(h.Host)
	h.User = strings.TrimSpace(h.User)
	h.Host, h.Port = splitHostPortSuffix(h.Host, h.Port)
	if h.Port <= 0 || h.Port > 65535 {
		h.Port = DefaultPort
	}
	h.Mode = NormalizeMode(h.Mode)
	tags := h.Tags[:0]
	for _, t := range h.Tags {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	h.Tags = tags
}

// Addr returns "host:port" suitable for net.Dial.
func (h TelnetHost) Addr() string {
	return net.JoinHostPort(h.Host, strconv.Itoa(h.Port))
}

// splitHostPortSuffix applies the "host:port" shorthand to a user-entered
// address, returning the address to store and the port to dial.
//
// A bracketed IPv6 literal ("[::1]", "[fe80::1%eth0]:2001") is unwrapped to
// its bare address. Addr() builds the dial target with net.JoinHostPort,
// which adds its own brackets, so keeping them here produced the invalid
// "[[::1]]:23" and a pasted ":port" after "]" was never extracted. Brackets
// around anything without a colon are left untouched (not an IPv6 literal),
// and an unparseable ":port" suffix leaves the host exactly as typed.
func splitHostPortSuffix(host string, port int) (string, int) {
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return host, port
		}
		bare := host[1:end]
		if !strings.Contains(bare, ":") {
			return host, port
		}
		rest := host[end+1:]
		if rest == "" {
			return bare, port
		}
		if strings.HasPrefix(rest, ":") {
			if n, err := strconv.Atoi(rest[1:]); err == nil && n > 0 && n <= 65535 {
				return bare, n
			}
		}
		return host, port
	}
	if strings.Count(host, ":") == 1 {
		if idx := strings.LastIndex(host, ":"); idx > 0 {
			if n, err := strconv.Atoi(host[idx+1:]); err == nil && n > 0 && n <= 65535 {
				return host[:idx], n
			}
		}
	}
	return host, port
}

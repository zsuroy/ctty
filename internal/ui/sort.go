package ui

import (
	"sort"
	"strings"

	"github.com/zsuroy/ctty/internal/config"
)

// sortHosts sorts hosts according to the current sort mode
func (m Model) sortHosts(hosts []config.SSHHost) []config.SSHHost {
	switch m.sortMode {
	case SortByName:
		return sortHostsByName(hosts)
	case SortByHostname:
		return sortHostsByHostname(hosts)
	case SortByTags:
		return sortHostsByTags(hosts)
	case SortByLastUsed:
		if m.historyManager != nil {
			return m.historyManager.SortHostsByLastUsed(hosts)
		}
		return sortHostsByName(hosts)
	default:
		return sortHostsByName(hosts)
	}
}

// sortHostsByName sorts a slice of SSH hosts alphabetically by name
func sortHostsByName(hosts []config.SSHHost) []config.SSHHost {
	sorted := make([]config.SSHHost, len(hosts))
	copy(sorted, hosts)

	sort.Slice(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
	})

	return sorted
}

// sortHostsByHostname sorts a slice of SSH hosts alphabetically by hostname
func sortHostsByHostname(hosts []config.SSHHost) []config.SSHHost {
	sorted := make([]config.SSHHost, len(hosts))
	copy(sorted, hosts)

	sort.Slice(sorted, func(i, j int) bool {
		h1 := strings.ToLower(sorted[i].Hostname)
		h2 := strings.ToLower(sorted[j].Hostname)
		if h1 == h2 {
			return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
		}
		return h1 < h2
	})

	return sorted
}

// sortHostsByTags sorts a slice of SSH hosts by tags (hosts with tags first, alphabetically)
func sortHostsByTags(hosts []config.SSHHost) []config.SSHHost {
	sorted := make([]config.SSHHost, len(hosts))
	copy(sorted, hosts)

	sort.Slice(sorted, func(i, j int) bool {
		t1 := strings.ToLower(strings.Join(sorted[i].Tags, " "))
		t2 := strings.ToLower(strings.Join(sorted[j].Tags, " "))

		// If one has tags and the other doesn't, the one with tags comes first
		if t1 != "" && t2 == "" {
			return true
		}
		if t1 == "" && t2 != "" {
			return false
		}
		if t1 == t2 {
			return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
		}
		return t1 < t2
	})

	return sorted
}

func hostHasTag(host config.SSHHost, targetTag string) bool {
	cleanTarget := strings.ToLower(strings.TrimPrefix(targetTag, "#"))
	for _, tag := range host.Tags {
		cleanTag := strings.ToLower(strings.TrimPrefix(tag, "#"))
		if cleanTag == cleanTarget {
			return true
		}
	}
	return false
}

// filterHosts filters hosts by name, hostname, user, tags and connection details
// (port, ProxyJump, ProxyCommand, identity and remote command).
func (m Model) filterHosts(query string) []config.SSHHost {
	var base []config.SSHHost
	if m.selectedTag != "" {
		for _, host := range m.hosts {
			if hostHasTag(host, m.selectedTag) {
				base = append(base, host)
			}
		}
	} else {
		base = m.hosts
	}

	words := strings.Fields(strings.TrimSpace(query))
	if len(words) == 0 {
		return m.sortHosts(base)
	}

	var current []config.SSHHost = base
	for _, word := range words {
		var matched []config.SSHHost
		wordLower := strings.ToLower(word)
		cleanWord := strings.TrimPrefix(wordLower, "#")

		for _, host := range current {
			isMatch := false

			// Match Name
			if strings.Contains(strings.ToLower(host.Name), wordLower) || strings.Contains(strings.ToLower(host.Name), cleanWord) {
				isMatch = true
			}
			// Match Hostname
			if !isMatch && (strings.Contains(strings.ToLower(host.Hostname), wordLower) || strings.Contains(strings.ToLower(host.Hostname), cleanWord)) {
				isMatch = true
			}
			// Match User
			if !isMatch && (strings.Contains(strings.ToLower(host.User), wordLower) || strings.Contains(strings.ToLower(host.User), cleanWord)) {
				isMatch = true
			}
			// Match connection details: port, jump host, key and remote command.
			if !isMatch {
				for _, field := range []string{
					host.Port, host.ProxyJump, host.ProxyCommand,
					host.Identity, host.IdentityAgent, host.RemoteCommand,
				} {
					if strings.Contains(strings.ToLower(field), wordLower) {
						isMatch = true
						break
					}
				}
			}
			// Match Tags
			if !isMatch {
				for _, tag := range host.Tags {
					tagLower := strings.ToLower(tag)
					if strings.Contains(tagLower, cleanWord) || strings.Contains("#"+tagLower, wordLower) {
						isMatch = true
						break
					}
				}
			}

			if isMatch {
				matched = append(matched, host)
			}
		}
		current = matched
		if len(current) == 0 {
			break
		}
	}

	return m.sortHosts(current)
}

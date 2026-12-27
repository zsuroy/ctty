package validation

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// hasControlChars reports whether s contains a control character — newline,
// carriage return, tab, NUL, DEL or any C0/C1 code point. ctty writes HostName
// verbatim and writes IdentityFile through formatSSHConfigValue (which only
// quotes spaces), so a control character in either value can break out of the
// single "Keyword value" line and inject arbitrary ssh_config directives. No
// legitimate hostname or file path contains one, so all of them are unsafe.
func hasControlChars(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return r < 0x20 || r == 0x7f || unicode.IsControl(r)
	})
}

// hasUnsafeHostnameChars reports whether s contains a character that cannot
// appear in a HostName value. On top of control characters, '#' is rejected:
// although OpenSSH only treats '#' as a comment at line start, rejecting it in
// a hostname costs nothing (no real host contains one) and keeps the value
// unambiguous no matter how it is re-serialized.
func hasUnsafeHostnameChars(s string) bool {
	return hasControlChars(s) || strings.ContainsRune(s, '#')
}

// ValidateHostname checks if a hostname is valid
// Accepts regular hostnames, IP addresses, and SSH tokens like %h, %p, %r, %u, %n, %C, %d, %i, %k, %L, %l, %T
func ValidateHostname(hostname string) bool {
	if len(hostname) == 0 || len(hostname) > 253 {
		return false
	}
	if strings.HasPrefix(hostname, ".") || strings.HasSuffix(hostname, ".") {
		return false
	}
	if strings.Contains(hostname, " ") || hasUnsafeHostnameChars(hostname) {
		return false
	}

	// Check if hostname contains SSH tokens (e.g., %h, %p, %r, %u, %n, etc.)
	// SSH tokens are documented in ssh_config(5) man page
	sshTokenRegex := regexp.MustCompile(`%[hprunCdiklLT]`)
	if sshTokenRegex.MatchString(hostname) {
		// If it contains SSH tokens, it's a valid SSH config construct. Unsafe
		// characters were already rejected above, so this cannot inject a new
		// line or directive when the value is written verbatim to ssh_config.
		return true
	}

	// RFC 1123: each label must start with alphanumeric, end with alphanumeric,
	// and contain only alphanumeric and hyphens. Labels are 1-63 chars.
	// A hostname is one or more labels separated by dots.
	hostnameRegex := regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9]|[a-zA-Z0-9]{0,62})?(\.[a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9]|[a-zA-Z0-9]{0,62})?)*$`)
	return hostnameRegex.MatchString(hostname)
}

// ValidateIP checks if an IP address is valid
func ValidateIP(ip string) bool {
	return net.ParseIP(ip) != nil
}

// ValidatePort checks if a port is valid
func ValidatePort(port string) bool {
	if port == "" {
		return true // Empty port defaults to 22
	}
	portNum, err := strconv.Atoi(port)
	return err == nil && portNum >= 1 && portNum <= 65535
}

// hasUnsafeAliasChars reports whether name contains characters that turn an
// ssh_config Host token into a pattern instead of a concrete alias. ctty's
// parser silently drops every Host name containing '*' or '?' (see
// parseSSHConfigFileWithProcessedFiles), OpenSSH also treats '['/']' classes
// and a leading '!' as negated patterns, and the parser strips surrounding
// quotes. Accepting any of these at add/edit time writes a host that vanishes
// on the next read (or never matches at connect time).
func hasUnsafeAliasChars(name string) bool {
	return strings.HasPrefix(name, "!") || strings.ContainsAny(name, `*?[]"`)
}

// ValidateHostName checks if a host name is valid for SSH config
func ValidateHostName(name string) bool {
	if len(name) == 0 || len(name) > 50 {
		return false
	}
	// A leading '-' is accepted by OpenSSH as a Host pattern but is parsed as
	// an option when ctty passes the alias to the ssh CLI (e.g.
	// "-oProxyCommand=..." or "-F/etc/passwd"). Reject it so an alias can
	// never inject ssh flags from a saved config.
	if strings.HasPrefix(name, "-") {
		return false
	}
	// Host name cannot contain whitespace, comment markers, or characters
	// that make it an SSH pattern rather than a real, readable alias.
	if strings.ContainsAny(name, " \t\n\r#") || hasUnsafeAliasChars(name) {
		return false
	}
	return true
}

// ValidateIdentityFile checks if an identity file path is valid
func ValidateIdentityFile(path string) bool {
	if path == "" {
		return true // Optional field
	}
	// Reject control characters before the token shortcut below: a path such
	// as "%h\nHost evil" used to pass unconditionally and, because
	// formatSSHConfigValue only quotes spaces, inject a new directive when
	// written to ssh_config.
	if hasControlChars(path) {
		return false
	}
	// SSH tokens (e.g. %d, %h, %r, %u) are resolved by SSH at connection time
	sshTokenRegex := regexp.MustCompile(`%[hprunCdiklLT]`)
	if sshTokenRegex.MatchString(path) {
		return true
	}
	// Expand environment variables ($VAR and ${VAR}); track undefined ones
	hasUndefined := false
	path = os.Expand(path, func(key string) string {
		val, ok := os.LookupEnv(key)
		if !ok {
			hasUndefined = true
			return "$" + key
		}
		return val
	})
	// If any variable was undefined, accept the path (SSH will report the error)
	if hasUndefined {
		return true
	}
	// Expand ~ to home directory
	if strings.HasPrefix(path, "~/") {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		path = filepath.Join(homeDir, path[2:])
	}
	_, err := os.Stat(path)
	return err == nil
}

// ValidateHost validates all host fields
func ValidateHost(name, hostname, port, identity string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("host name is required")
	}

	if !ValidateHostName(name) {
		return fmt.Errorf("invalid host name: cannot contain spaces, quotes, wildcard characters or a leading '!' or '-'")
	}

	if strings.TrimSpace(hostname) == "" {
		return fmt.Errorf("hostname/IP is required")
	}

	if !ValidateHostname(hostname) && !ValidateIP(hostname) {
		return fmt.Errorf("invalid hostname or IP address format")
	}

	if !ValidatePort(port) {
		return fmt.Errorf("port must be between 1 and 65535")
	}

	if identity != "" && !ValidateIdentityFile(identity) {
		return fmt.Errorf("identity file does not exist: %s", identity)
	}

	return nil
}

package hostimport

import (
	"fmt"
	"strconv"
	"strings"
)

// SanitizeAlias turns a display name into a plain OpenSSH Host token.
//
// A Host token must survive a write/read round trip: ctty's own config parser
// drops every alias containing '*' or '?' (it treats them as wildcard
// patterns), strips surrounding quotes, and OpenSSH reads a leading '!' as a
// negation. Importing a profile named e.g. "web?1" or "db*prod" used to write
// a Host block that the very next read silently ignored, so the host vanished
// from ctty. Replace those characters with '-' so the imported alias is
// always a literal, parseable name. A leading '-' (or '!') is additionally
// dangerous because ctty passes the alias to the ssh CLI, which would treat it
// as an option; rewrite it to '_' instead.
func SanitizeAlias(name, fallback string) string {
	alias := cleanAliasToken(name)
	if alias == "" {
		alias = cleanAliasToken(fallback)
	}
	return alias
}

// cleanAliasToken collapses whitespace into hyphens and rewrites characters
// that would turn the result into an OpenSSH pattern, be altered by the config
// parser, or be parsed as an ssh option at connect time.
func cleanAliasToken(s string) string {
	alias := strings.Join(strings.Fields(strings.TrimSpace(s)), "-")
	alias = aliasCleanup.Replace(alias)
	prefix := 0
	for prefix < len(alias) && (alias[prefix] == '!' || alias[prefix] == '-') {
		prefix++
	}
	if prefix > 0 {
		alias = strings.Repeat("_", prefix) + alias[prefix:]
	}
	return alias
}

var aliasCleanup = strings.NewReplacer("*", "-", "?", "-", `"`, "-")

// UniqueAlias returns base, or base-2, base-3, … if already used.
func UniqueAlias(base string, used map[string]bool) string {
	if base == "" {
		base = "imported-host"
	}
	if !used[base] {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !used[cand] {
			return cand
		}
	}
}

// PortString normalizes YAML/JSON numbers or strings into a port.
func PortString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.Itoa(int(x))
	case string:
		return strings.TrimSpace(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

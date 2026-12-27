package config

import (
	"strings"
	"testing"
)

// TestParseSSHOptionsFromCommandTokenization guards the conversion from
// `ssh -o` command-line options to ssh_config "Keyword value" lines. The old
// implementation split the whole string on the literal substring "-o" and then
// ReplaceAll'd every "=", which corrupted legitimate values:
//
//   - a value merely containing "-o" (e.g. "id_rsa-ops", "foo-o-bar") was
//     split into a second bogus option;
//   - a value containing "=" (e.g. a ProxyCommand with an inline env assignment)
//     had every "=" turned into a space.
//
// Only "-o" that starts a flag token (start of string or after whitespace) is a
// separator, and only the first "=" of each token separates keyword from value.
func TestParseSSHOptionsFromCommandTokenization(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{
			name:  "plain options",
			input: "-o Compression=yes -o ServerAliveInterval=60",
			want:  []string{"Compression yes", "ServerAliveInterval 60"},
		},
		{
			name:  "value containing -o substring",
			input: "-o IdentityFile=~/.ssh/id_rsa-ops -o Compression=yes",
			want:  []string{"IdentityFile ~/.ssh/id_rsa-ops", "Compression yes"},
		},
		{
			name:  "value containing multiple -o substrings",
			input: "-o ControlPath=/tmp/foo-o-bar-o-baz -o Compression=yes",
			want:  []string{"ControlPath /tmp/foo-o-bar-o-baz", "Compression yes"},
		},
		{
			name:  "value containing equals sign",
			input: "-o ProxyCommand=FOO=bar -o ServerAliveInterval=60",
			want:  []string{"ProxyCommand FOO=bar", "ServerAliveInterval 60"},
		},
		{
			name:  "proxied command with args and equals",
			input: "-o ProxyCommand=ssh -o LogLevel=ERROR -o StrictHostKeyChecking=yes",
			want:  []string{"ProxyCommand ssh", "LogLevel ERROR", "StrictHostKeyChecking yes"},
		},
		{
			name:  "flag without equals uses space separator",
			input: "-o Compression yes -o ServerAliveInterval 60",
			want:  []string{"Compression yes", "ServerAliveInterval 60"},
		},
		{
			name:  "config-format input passes through",
			input: "Compression yes\nServerAliveInterval 60",
			want:  []string{"Compression yes", "ServerAliveInterval 60"},
		},
		{
			name:  "config-format input with -o substring preserved",
			input: "IdentityFile ~/.ssh/id_rsa-ops",
			want:  []string{"IdentityFile ~/.ssh/id_rsa-ops"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseSSHOptionsFromCommand(tt.input)
			lines := strings.Split(got, "\n")
			if len(lines) != len(tt.want) {
				t.Fatalf("ParseSSHOptionsFromCommand(%q) = %q -> %d lines, want %d (%v)",
					tt.input, got, len(lines), len(tt.want), tt.want)
			}
			for i := range lines {
				if lines[i] != tt.want[i] {
					t.Errorf("line %d = %q, want %q (full output %q)", i, lines[i], tt.want[i], got)
				}
			}
		})
	}
}

// TestParseSSHOptionsFromCommandRoundTrip verifies that formatting config
// options into a command line and parsing them back is lossless for values
// containing "=" and "-o" substrings.
func TestParseSSHOptionsFromCommandRoundTrip(t *testing.T) {
	original := "ProxyCommand FOO=bar\nIdentityFile ~/.ssh/id_rsa-ops\nCompression yes"
	formatted := FormatSSHOptionsForCommand(original)
	got := ParseSSHOptionsFromCommand(formatted)
	if got != original {
		t.Errorf("round trip mismatch:\n formatted: %q\n got:       %q\n want:      %q",
			formatted, got, original)
	}
}

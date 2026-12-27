package ui

import (
	"runtime"
	"strings"
	"testing"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
)

// expectQuote renders the shell quoting we expect a copied command to use on
// the current OS, independently of the production helper. Safe tokens stay
// bare; anything with spaces or metacharacters is quoted for the target shell.
func expectQuote(s string) string {
	if runtime.GOOS == "windows" {
		if s == "" {
			return `""`
		}
		if strings.IndexFunc(s, func(r rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@+=-.,:/\\~", r)
		}) < 0 {
			return s
		}
		var b strings.Builder
		b.WriteByte('"')
		bs := 0
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == '\\' {
				bs++
				continue
			}
			if c == '"' {
				for k := 0; k < bs*2+1; k++ {
					b.WriteByte('\\')
				}
				b.WriteByte('"')
				bs = 0
				continue
			}
			for k := 0; k < bs; k++ {
				b.WriteByte('\\')
			}
			bs = 0
			b.WriteByte(c)
		}
		for k := 0; k < bs*2; k++ {
			b.WriteByte('\\')
		}
		b.WriteByte('"')
		return b.String()
	}
	if s == "" {
		return `''`
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-~", r)
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func TestFormatSSHCommandQuotesPathsWithSpaces(t *testing.T) {
	host := config.SSHHost{
		Name:      "web",
		Hostname:  "10.0.0.5",
		Port:      "2222",
		User:      "dev user",
		Identity:  "/home/John Doe/.ssh/my key.pem",
		ProxyJump: "user@bastion jump",
	}
	configFile := "/home/John Doe/.ssh/config"
	want := strings.Join([]string{
		"ssh",
		"-F", expectQuote(configFile),
		"-p", "2222",
		"-i", expectQuote(host.Identity),
		"-J", expectQuote(host.ProxyJump),
		expectQuote("dev user@10.0.0.5"),
	}, " ")
	if got := FormatSSHCommand(host, configFile); got != want {
		t.Errorf("FormatSSHCommand() = %q, want %q", got, want)
	}
}

func TestFormatSSHCommandQuotesShellMetacharacters(t *testing.T) {
	// A path or ProxyJump containing shell syntax must not be interpreted by
	// the shell when the copied command is pasted.
	host := config.SSHHost{
		Name:      "web",
		Hostname:  "10.0.0.5",
		Identity:  `/home/me/key$(whoami)` + "'" + `x`,
		ProxyJump: "bastion; rm -rf /",
	}
	want := strings.Join([]string{
		"ssh",
		"-i", expectQuote(host.Identity),
		"-J", expectQuote(host.ProxyJump),
		expectQuote(host.Hostname),
	}, " ")
	if got := FormatSSHCommand(host, ""); got != want {
		t.Errorf("FormatSSHCommand() = %q, want %q", got, want)
	}
}

func TestFormatOtherCommandsQuoteSpecialValues(t *testing.T) {
	telnet := FormatTelnetCommand(telnetconfig.TelnetHost{Host: "my switch", Port: 2323})
	if want := "telnet " + expectQuote("my switch") + " 2323"; telnet != want {
		t.Errorf("FormatTelnetCommand() = %q, want %q", telnet, want)
	}

	serial := FormatSerialCommand(serialconfig.SerialDevice{Device: "COM 3", BaudRate: 115200})
	if want := "picocom -b 115200 " + expectQuote("COM 3"); serial != want {
		t.Errorf("FormatSerialCommand() = %q, want %q", serial, want)
	}

	ftp := FormatFTPCommand(ftpconfig.FTPSite{Host: "ftp.example.com", Port: 21, User: "john doe"})
	if want := "ftp " + expectQuote("ftp://john doe@ftp.example.com:21"); ftp != want {
		t.Errorf("FormatFTPCommand() = %q, want %q", ftp, want)
	}
}

func TestQuoteShellArgPOSIX(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", `''`},
		{"web1.example.com", "web1.example.com"},
		{"~/.ssh/id_rsa", "~/.ssh/id_rsa"},
		{"ubuntu@10.0.0.5", "ubuntu@10.0.0.5"},
		{"-p2222", "-p2222"},
		{"/home/John Doe/.ssh/config", `'/home/John Doe/.ssh/config'`},
		{`/home/me/key$(whoami)`, `'/home/me/key$(whoami)'`},
		{"key'with'quote", `'key'\''with'\''quote'`},
		{`C:\Users\me\config`, `'C:\Users\me\config'`},
		{"a; rm -rf /", `'a; rm -rf /'`},
	}
	for _, tt := range tests {
		if got := quoteShellArg(tt.in, "linux"); got != tt.want {
			t.Errorf("quoteShellArg(%q, linux) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestQuoteShellArgWindows(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", `""`},
		{"web1.example.com", "web1.example.com"},
		{`C:\Users\me\.ssh\config`, `C:\Users\me\.ssh\config`},
		{"C:\\Users\\John Doe\\.ssh\\config", `"C:\Users\John Doe\.ssh\config"`},
		{`C:\Users\my dir\`, `"C:\Users\my dir\\"`},
		{`say "hi"`, `"say \"hi\""`},
		{`C:\dir with space\"`, `"C:\dir with space\\\""`},
		{"bastion & whoami", `"bastion & whoami"`},
		{"%COMSPEC%", `"%COMSPEC%"`},
	}
	for _, tt := range tests {
		if got := quoteShellArg(tt.in, "windows"); got != tt.want {
			t.Errorf("quoteShellArg(%q, windows) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

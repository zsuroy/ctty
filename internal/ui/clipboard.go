package ui

import (
	"encoding/base64"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/ftpconfig"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
)

// copyToClipboard copies text to the system clipboard using the standard OSC 52 escape sequence.
// This works seamlessly across local terminals, SSH jump hosts, tmux sessions, and remote servers.
func copyToClipboard(text string) {
	b64 := base64.StdEncoding.EncodeToString([]byte(text))
	var seq string
	if os.Getenv("TMUX") != "" {
		// Wrap in tmux DCS pass-through escape sequence
		seq = fmt.Sprintf("\x1bPtmux;\x1b\x1b]52;c;%s\x07\x1b\\", b64)
	} else {
		seq = fmt.Sprintf("\x1b]52;c;%s\x07", b64)
	}
	_, _ = os.Stdout.WriteString(seq)
}

// FormatSSHCommand formats a complete, runnable SSH command for the given host.
// Every argument is shell-quoted for the current platform so paths and host
// fields containing spaces or shell metacharacters survive being pasted into a
// terminal intact.
func FormatSSHCommand(host config.SSHHost, configFile string) string {
	var parts []string
	parts = append(parts, "ssh")
	if configFile != "" {
		parts = append(parts, "-F", quoteShellArg(configFile, runtime.GOOS))
	}
	if host.Port != "" && host.Port != "22" {
		parts = append(parts, "-p", quoteShellArg(host.Port, runtime.GOOS))
	}
	if host.Identity != "" {
		parts = append(parts, "-i", quoteShellArg(host.Identity, runtime.GOOS))
	}
	if host.ProxyJump != "" {
		parts = append(parts, "-J", quoteShellArg(host.ProxyJump, runtime.GOOS))
	}

	target := host.Name
	if host.Hostname != "" && host.Hostname != host.Name {
		if host.User != "" {
			target = fmt.Sprintf("%s@%s", host.User, host.Hostname)
		} else {
			target = host.Hostname
		}
	} else if host.User != "" {
		target = fmt.Sprintf("%s@%s", host.User, host.Name)
	}
	parts = append(parts, quoteShellArg(target, runtime.GOOS))
	return strings.Join(parts, " ")
}

// FormatTelnetCommand formats a runnable telnet command for the given host.
func FormatTelnetCommand(h telnetconfig.TelnetHost) string {
	port := h.Port
	if port == 0 {
		port = 23
	}
	return fmt.Sprintf("telnet %s %d", quoteShellArg(h.Host, runtime.GOOS), port)
}

// FormatSerialCommand formats a runnable serial command (using picocom) for the given device.
func FormatSerialCommand(dev serialconfig.SerialDevice) string {
	baud := dev.BaudRate
	if baud == 0 {
		baud = 115200
	}
	return fmt.Sprintf("picocom -b %d %s", baud, quoteShellArg(dev.Device, runtime.GOOS))
}

// FormatFTPCommand formats a runnable ftp command for the given site.
func FormatFTPCommand(site ftpconfig.FTPSite) string {
	port := site.Port
	if port == 0 {
		port = 21
	}
	url := fmt.Sprintf("ftp://%s:%d", site.Host, port)
	if site.User != "" {
		url = fmt.Sprintf("ftp://%s@%s:%d", site.User, site.Host, port)
	}
	return "ftp " + quoteShellArg(url, runtime.GOOS)
}

// quoteShellArg quotes one argument for a shell command copied to the
// clipboard. Paths and user-supplied fields can contain spaces or shell
// metacharacters (for example "C:\Users\John Doe\.ssh\config",
// "~/.ssh/my key.pem" or "bastion; rm -rf /"); joining them verbatim produced
// a command that either failed or ran unintended shell syntax when pasted.
// Tokens made only of safe characters are left bare so ordinary commands stay
// readable, including leading "~" for shell tilde expansion.
func quoteShellArg(s, goos string) string {
	if goos == "windows" {
		if safeShellArg(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@+=-.,:/\\~") {
			return s
		}
		return quoteWindowsArg(s)
	}
	if safeShellArg(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-~") {
		return s
	}
	// POSIX single quotes preserve every character literally, including
	// backslashes, $ expansions and backticks; embed a single quote as '\''.
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func safeShellArg(s, safeChars string) bool {
	if s == "" {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return !strings.ContainsRune(safeChars, r)
	}) < 0
}

// quoteWindowsArg wraps s in double quotes using the Windows command-line
// escaping rules: a backslash before a quote must be doubled, and trailing
// backslashes before the closing quote must be doubled so they stay literal.
func quoteWindowsArg(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			backslashes++
			continue
		}
		if c == '"' {
			for k := 0; k < backslashes*2+1; k++ {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			backslashes = 0
			continue
		}
		for k := 0; k < backslashes; k++ {
			b.WriteByte('\\')
		}
		backslashes = 0
		b.WriteByte(c)
	}
	for k := 0; k < backslashes*2; k++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

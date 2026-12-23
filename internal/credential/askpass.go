package credential

import (
	"cmp"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/zsuroy/ctty/internal/config"
	"golang.org/x/term"
)

// BuildSSHEnv constructs the SSH environment, deferring credential
// lookup to the AskPass callback for each hop.
func BuildSSHEnv(target, configFile string, interactive bool) []string {
	env := os.Environ()
	if selfPath, err := os.Executable(); err == nil {
		env = append(env,
			"SSH_ASKPASS="+selfPath,
			"SSH_ASKPASS_REQUIRE=force",
			"CTTY_ASKPASS=1",
			"CTTY_ASKPASS_TARGET="+target,
			"CTTY_ASKPASS_CONFIG="+configFile,
			"CTTY_ASKPASS_INTERACTIVE="+strconv.FormatBool(interactive),
			"DISPLAY=ctty:0",
		)
	}
	return env
}

func IsAskPass() bool {
	return os.Getenv("CTTY_ASKPASS") == "1"
}

func HandleAskPass() int {
	if len(os.Args) != 2 {
		return 1
	}
	// Resolve credentials per hop from the prompt in os.Args[1].
	pass, err := askPassResponse(os.Args[1], promptPassword)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := fmt.Print(pass); err != nil {
		return 1
	}
	return 0
}

func askPassResponse(prompt string, readPassword func(string) (string, error)) (string, error) {
	pass, err := askPassPassword(prompt)
	if err == nil || os.Getenv("CTTY_ASKPASS_INTERACTIVE") != "true" || os.Getenv("SSH_ASKPASS_PROMPT") != "" {
		return pass, err
	}
	return readPassword(prompt)
}

func askPassPassword(prompt string) (string, error) {
	identity, ok := strings.CutSuffix(strings.TrimSpace(prompt), "'s password:")
	if !ok || os.Getenv("SSH_ASKPASS_PROMPT") != "" {
		return "", fmt.Errorf("askpass: unsupported prompt")
	}
	var hosts []config.SSHHost
	var err error
	if path := os.Getenv("CTTY_ASKPASS_CONFIG"); path != "" {
		hosts, err = config.ParseSSHConfigFile(path)
	} else {
		hosts, err = config.ParseSSHConfig()
	}
	if err != nil {
		return "", err
	}
	alias, err := matchAskPassHost(hosts, os.Getenv("CTTY_ASKPASS_TARGET"), identity)
	if err != nil {
		return "", err
	}
	pass, ok := GetPassword(alias)
	if !ok || pass == "" {
		return "", fmt.Errorf("askpass: no saved password for %s", alias)
	}
	return pass, nil
}

func matchAskPassHost(hosts []config.SSHHost, target, identity string) (string, error) {
	byName := make(map[string]config.SSHHost, len(hosts))
	for _, h := range hosts {
		key := strings.ToLower(h.Name)
		if _, exists := byName[key]; exists {
			byName[key] = config.SSHHost{} // Mark duplicate aliases as ambiguous.
			continue
		}
		byName[key] = h
	}

	var alias string
	pending := []string{target}
	for len(pending) > 0 {
		i := len(pending) - 1
		spec := strings.TrimSpace(pending[i])
		pending = pending[:i]
		var user string
		if at := strings.LastIndexByte(spec, '@'); at >= 0 {
			user, spec = spec[:at], spec[at+1:]
		}
		if name, _, err := net.SplitHostPort(spec); err == nil {
			spec = name
		}
		key := strings.ToLower(spec)
		h := byName[key]
		if h.Name == "" {
			return "", fmt.Errorf("askpass: unknown, duplicate or repeated host %q", spec)
		}
		delete(byName, key) // Reject cycles.

		// In "a,b", OpenSSH reaches b via a, overriding b's own ProxyJump.
		if len(pending) == 0 && h.ProxyJump != "" && !strings.EqualFold(h.ProxyJump, "none") {
			pending = strings.Split(h.ProxyJump, ",")
		}
		login := cmp.Or(user, h.User)
		host, ok := strings.CutPrefix(identity, login+"@")
		if login == "" || !ok || !strings.EqualFold(host, cmp.Or(h.Hostname, h.Name)) {
			continue
		}
		if alias != "" || (h.User != "" && login != h.User) {
			return "", fmt.Errorf("askpass: ambiguous host or overridden user")
		}
		alias = h.Name
	}
	if alias == "" {
		return "", fmt.Errorf("askpass: unknown host")
	}
	return alias, nil
}

// Use the terminal because stdin may be a proxy pipe and stdout goes to OpenSSH.
func promptPassword(prompt string) (string, error) {
	device := "/dev/tty"
	if runtime.GOOS == "windows" {
		device = "CONIN$"
	}
	in, err := os.OpenFile(device, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out := in
	if runtime.GOOS == "windows" {
		out, err = os.OpenFile("CONOUT$", os.O_WRONLY, 0)
		if err != nil {
			return "", err
		}
		defer out.Close()
	}
	if _, err := fmt.Fprint(out, prompt); err != nil {
		return "", err
	}
	answer, err := term.ReadPassword(int(in.Fd()))
	fmt.Fprintln(out)
	return string(answer), err
}

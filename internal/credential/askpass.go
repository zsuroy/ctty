package credential

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"golang.org/x/term"
)

// askpassEnvKeys are the environment variables ctty owns when it asks a child
// ssh process to use its built-in askpass callback. They must be set by ctty,
// never inherited from the user's shell: on Unix the CLI hands the environment
// straight to execve, where getenv() returns the FIRST match, so a stale value
// appearing earlier in the slice silently overrides ctty's own. A desktop
// session commonly sets SSH_ASKPASS to a keyring helper, and an exported
// SSH_ASKPASS_REQUIRE=never would disable askpass entirely.
var askpassEnvKeys = []string{
	"SSH_ASKPASS",
	"SSH_ASKPASS_REQUIRE",
	"SSH_ASKPASS_PROMPT",
	"CTTY_ASKPASS_TOKEN", // Strip tokens left over from older versions.
	"CTTY_ASKPASS_TARGET",
	"CTTY_ASKPASS_CONFIG",
	"CTTY_ASKPASS_INTERACTIVE",
	"CTTY_ASKPASS_OPTIONS",
	"DISPLAY",
}

// AskpassEnv replaces inherited askpass settings and installs ctty's callback
// when the destination or a ProxyJump hop has a saved password. Only connection
// metadata goes into the environment; the callback looks up the password.
func AskpassEnv(base []string, target, configFile string, interactive bool) []string {
	env := stripAskpassEnv(base)
	if !hasAskpassPassword(target, configFile) {
		return env
	}
	selfPath, err := os.Executable()
	if err != nil {
		return env
	}
	return append(env,
		"SSH_ASKPASS="+selfPath,
		"SSH_ASKPASS_REQUIRE=force",
		"CTTY_ASKPASS_TARGET="+target,
		"CTTY_ASKPASS_CONFIG="+configFile,
		"CTTY_ASKPASS_INTERACTIVE="+strconv.FormatBool(interactive),
		"DISPLAY=ctty:0",
	)
}

// AskpassCommandEnv resolves the destination with the exact SSH arguments,
// including the remote command for Match command. Only effective connection
// options are inherited by the askpass callback.
func AskpassCommandEnv(env, args []string) []string {
	if len(AskpassAuthOptions(env)) == 0 {
		return env
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	options, err := resolveAskpassOptions(ctx, args, env)
	if err != nil {
		return append(env, "CTTY_ASKPASS_OPTIONS=")
	}
	data, _ := json.Marshal(options)
	return append(env, "CTTY_ASKPASS_OPTIONS="+string(data))
}

func hasAskpassPassword(target, configFile string) bool {
	if pass, ok := GetPassword(target); ok && pass != "" {
		return true
	}
	hops, err := loadAskpassChain(target, configFile)
	if err != nil {
		return false
	}
	for _, hop := range hops {
		if pass, ok := GetPassword(hop.host.Name); ok && pass != "" {
			return true
		}
	}
	return false
}

// stripAskpassEnv returns base without any entry for a managed key. The
// comparison is on the part before the first '=' so an empty value (e.g.
// "SSH_ASKPASS=") is still removed.
func stripAskpassEnv(base []string) []string {
	env := make([]string, 0, len(base)+len(askpassEnvKeys))
	for _, kv := range base {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if isAskpassEnvKey(key) {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func isAskpassEnvKey(key string) bool {
	for _, managed := range askpassEnvKeys {
		if key == managed {
			return true
		}
	}
	return false
}

// AskpassAuthOptions returns the ssh options required when ctty's built-in
// askpass helper was installed in env (SSH_ASKPASS_REQUIRE=force). OpenSSH's
// BatchMode=yes disables the password and keyboard-interactive auth methods
// outright (authmethod_is_enabled), so SSH_ASKPASS can never be consulted
// while it is set. Only relax BatchMode when a password helper is present;
// NumberOfPasswordPrompts=1 avoids repeated wrong-password attempts against
// the remote server. Returns nil when no askpass password is available, so
// callers can keep their own default authentication behaviour.
func AskpassAuthOptions(env []string) []string {
	for _, kv := range env {
		if kv == "SSH_ASKPASS_REQUIRE=force" {
			return []string{"-o", "BatchMode=no", "-o", "NumberOfPasswordPrompts=1"}
		}
	}
	return nil
}

// SSHAuthOptions returns the complete BatchMode options for a child ssh: the
// askpass-relaxed pair when a saved password is available, otherwise
// BatchMode=yes to keep non-interactive probes from ever prompting.
func SSHAuthOptions(env []string) []string {
	if opts := AskpassAuthOptions(env); opts != nil {
		return opts
	}
	return []string{"-o", "BatchMode=yes"}
}

func IsAskPass() bool {
	return os.Getenv("CTTY_ASKPASS_TARGET") != "" && os.Getenv("SSH_ASKPASS_REQUIRE") == "force"
}

func HandleAskPass() int {
	if len(os.Args) != 2 {
		return 1
	}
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
	hops, err := loadAskpassChain(os.Getenv("CTTY_ASKPASS_TARGET"), os.Getenv("CTTY_ASKPASS_CONFIG"))
	if err != nil {
		return "", err
	}
	var destinationOptions map[string]string
	if raw, ok := os.LookupEnv("CTTY_ASKPASS_OPTIONS"); ok {
		if err := json.Unmarshal([]byte(raw), &destinationOptions); err != nil {
			return "", fmt.Errorf("askpass: could not resolve destination options")
		}
	}
	if err := resolveAskpassPrompts(hops, os.Getenv("CTTY_ASKPASS_CONFIG"), destinationOptions); err != nil {
		return "", err
	}
	alias, err := matchAskPassHost(hops, identity)
	if err != nil {
		return "", err
	}
	pass, ok := GetPassword(alias)
	if !ok || pass == "" {
		return "", fmt.Errorf("askpass: no saved password for %s", alias)
	}
	return pass, nil
}

type askpassHop struct {
	host           config.SSHHost
	user           string
	port           string
	jump           string
	promptHost     string
	effectiveUser  string
	effectivePort  string
	configuredPort string
}

func loadAskpassChain(target, configFile string) ([]askpassHop, error) {
	var hosts []config.SSHHost
	var err error
	if configFile != "" {
		hosts, err = config.ParseSSHConfigFile(configFile)
	} else {
		hosts, err = config.ParseSSHConfig()
	}
	if err != nil {
		return nil, err
	}
	return askpassChain(hosts, target)
}

func askpassChain(hosts []config.SSHHost, target string) ([]askpassHop, error) {
	byName := make(map[string]config.SSHHost, len(hosts))
	for _, h := range hosts {
		key := strings.ToLower(h.Name)
		if _, exists := byName[key]; exists {
			byName[key] = config.SSHHost{} // Mark duplicate aliases as ambiguous.
			continue
		}
		byName[key] = h
	}

	var hops []askpassHop
	pending := []string{target}
	for len(pending) > 0 {
		i := len(pending) - 1
		spec := strings.TrimSpace(pending[i])
		pending = pending[:i]
		var jumpUser string
		if at := strings.LastIndexByte(spec, '@'); at >= 0 {
			jumpUser, spec = spec[:at], spec[at+1:]
		}
		var jumpPort string
		if name, port, err := net.SplitHostPort(spec); err == nil {
			spec, jumpPort = name, port
		}
		key := strings.ToLower(spec)
		h := byName[key]
		if h.Name == "" {
			return nil, fmt.Errorf("askpass: unknown, duplicate or repeated host %q", spec)
		}
		delete(byName, key) // Reject cycles.

		// In "a,b", OpenSSH reaches b via a, overriding b's own ProxyJump.
		jump := strings.Join(pending, ",")
		hops = append(hops, askpassHop{host: h, user: jumpUser, port: jumpPort, jump: jump})
		if jump == "" && !noProxyJump(h.ProxyJump) {
			pending = strings.Split(h.ProxyJump, ",")
		}
	}
	return hops, nil
}

func noProxyJump(jump string) bool {
	return jump == "" || strings.EqualFold(jump, "none")
}

// OpenSSH applies Host/Match/Include rules before constructing its password
// prompt. Ask the same client for its effective options without connecting.
func resolveAskpassPrompts(hops []askpassHop, configFile string, destinationOptions map[string]string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for i := range hops {
		hop := &hops[i]
		options := destinationOptions
		if i > 0 || options == nil {
			var args []string
			if configFile != "" {
				args = append(args, "-F", configFile)
			}
			if hop.user != "" {
				args = append(args, "-l", hop.user)
			}
			if hop.jump != "" {
				args = append(args, "-J", hop.jump)
			}
			args = append(args, "--", hop.host.Name)

			if hop.port != "" {
				configured, err := resolveAskpassOptions(ctx, args, os.Environ())
				if err != nil || configured["port"] == "" {
					return fmt.Errorf("askpass: could not resolve configured port for %s", hop.host.Name)
				}
				hop.configuredPort = configured["port"]
				args = append([]string{"-p", hop.port}, args...)
			}
			var err error
			options, err = resolveAskpassOptions(ctx, args, os.Environ())
			if err != nil {
				return fmt.Errorf("askpass: resolve SSH options for %s: %w", hop.host.Name, err)
			}
		}
		expectedJump := cmp.Or(hop.jump, hop.host.ProxyJump)
		actualJump := options["proxyjump"]
		if expectedJump != actualJump && !(noProxyJump(expectedJump) && noProxyJump(actualJump)) {
			return fmt.Errorf("askpass: effective SSH jump chain differs at %s", hop.host.Name)
		}
		hop.effectiveUser, hop.effectivePort = options["user"], options["port"]
		host := cmp.Or(options["hostkeyalias"], options["hostname"])
		if hop.effectiveUser == "" || hop.effectivePort == "" || host == "" {
			return fmt.Errorf("askpass: incomplete SSH options for %s", hop.host.Name)
		}
		hop.promptHost = host
	}
	return nil
}

func resolveAskpassOptions(ctx context.Context, args, env []string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, "ssh", append([]string{"-G"}, args...)...)
	cmd.Env = env
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	options := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "user", "port", "hostname", "hostkeyalias", "proxyjump":
			options[key] = value
		}
	}
	return options, nil
}

func matchAskPassHost(hops []askpassHop, identity string) (string, error) {
	var alias string
	for _, hop := range hops {
		host, ok := strings.CutPrefix(identity, hop.effectiveUser+"@")
		if !ok || !strings.EqualFold(host, hop.promptHost) {
			continue
		}
		h := hop.host
		if alias != "" || (h.User != "" && hop.effectiveUser != h.User) {
			return "", fmt.Errorf("askpass: ambiguous host or overridden user")
		}
		if hop.port != "" && hop.effectivePort != hop.configuredPort {
			return "", fmt.Errorf("askpass: overridden port for %s", h.Name)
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

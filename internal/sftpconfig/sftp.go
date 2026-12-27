package sftpconfig

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SFTPClient wraps an SSH connection + one reused SFTP session.
// All remote ops share that session and are serialized with mu so a
// directory refresh cannot overlap an in-flight upload/download.
type SFTPClient struct {
	sshClient *ssh.Client
	// Jump hosts must stay alive for as long as the target connection uses
	// them; closing them early would drop every SFTP operation.
	jumpClients []*ssh.Client
	// A ProxyCommand child also has to outlive every SFTP operation.
	proxyCmd   *proxyCommandConn
	sftp       *sftpWrapper
	mu         sync.Mutex
	host       config.SSHHost
	configFile string
}

// RemoteEntry represents a file/dir entry on the remote host.
type RemoteEntry struct {
	Name     string
	LongName string
	IsDir    bool
	Size     int64
	ModTime  time.Time
	Mode     string
}

// effectiveHost holds the connection settings resolved for an SSH host.
// IdentityFiles is ordered: explicit/merged config entries first (as
// OpenSSH resolves them, including Host * defaults), followed by the
// standard default key paths as a fallback.
type effectiveHost struct {
	name          string
	hostname      string
	user          string
	port          string
	identityAgent string
	identityFiles []string
	// proxyJump is the effective ProxyJump value from ssh -G (or ctty's
	// config parser when ssh is unavailable). empty/"none" means no jump.
	proxyJump string
	// proxyCommand is the effective ProxyCommand from ssh -G (or ctty's
	// config parser). empty/"none" means no external proxy command.
	proxyCommand string
	// strictHostKeyChecking is the effective StrictHostKeyChecking value.
	// Empty means OpenSSH's default (accept-new for ctty's TOFU behavior).
	strictHostKeyChecking string
	// userKnownHostsFiles are the effective UserKnownHostsFile paths. Empty
	// means the default (~/.ssh/known_hosts).
	userKnownHostsFiles []string
	// connectTimeout is the effective ConnectTimeout (ssh -G, or ctty's
	// parser when ssh is unavailable). Zero means unset: use the default.
	connectTimeout time.Duration
}

// runSSHG shells out to ssh -G so SFTP honors the same effective config as
// the system ssh client (Host * defaults, Include files, multiple
// IdentityFile entries). It is a var for tests.
var runSSHG = func(hostName, configFile string) ([]byte, error) {
	args := []string{"-G"}
	if configFile != "" {
		args = append(args, "-F", configFile)
	}
	args = append(args, "--", hostName)
	return exec.Command("ssh", args...).Output()
}

// dialAgent is a seam for tests; it dials the platform SSH agent endpoint.
var dialAgent = dialSSHAgent

// defaultConnectTimeout bounds the TCP connect and, separately, the SSH
// handshake when neither ConnectTimeout nor an override is set.
const defaultConnectTimeout = 15 * time.Second

// sshDial is a seam for tests; production dials the SSH server and applies
// cfg.Timeout to both the TCP connect and the SSH handshake. ssh.Dial only
// bounds the TCP connect.
var sshDial = dialSSH

// The remaining seams let tests exercise ProxyJump chaining without opening
// real sockets or performing a real SSH handshake.
var newSSHClientConn = ssh.NewClientConn
var newSSHClient = ssh.NewClient
var dialViaClient = func(c *ssh.Client, addr string) (net.Conn, error) {
	return c.Dial("tcp", addr)
}

type connectTimeoutKey struct{}

// WithConnectTimeout returns a context that makes Connect* use d for the TCP
// connect and SSH handshake of every hop, taking precedence over the SSH
// config's ConnectTimeout. d <= 0 leaves ctx unchanged.
func WithConnectTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, connectTimeoutKey{}, d)
}

// applyConnectTimeoutOverride applies a WithConnectTimeout override to eff.
func applyConnectTimeoutOverride(ctx context.Context, eff effectiveHost) effectiveHost {
	if d, ok := ctx.Value(connectTimeoutKey{}).(time.Duration); ok && d > 0 {
		eff.connectTimeout = d
	}
	return eff
}

// timeoutOrDefault returns the effective ConnectTimeout, or the 15s default
// when it is unset, zero or negative.
func (e effectiveHost) timeoutOrDefault() time.Duration {
	if e.connectTimeout > 0 {
		return e.connectTimeout
	}
	return defaultConnectTimeout
}

// ParseConnectTimeout parses an OpenSSH ConnectTimeout value: whole seconds
// ("10") or a time string with s/m/h/d/w units ("90s", "1m30s"). ssh -G
// prints "none" when unset. Anything unset, zero or invalid yields 0, which
// callers treat as "use the default".
func ParseConnectTimeout(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return 0
	}
	var total time.Duration
	for v != "" {
		i := 0
		for i < len(v) && v[i] >= '0' && v[i] <= '9' {
			i++
		}
		if i == 0 || i > 9 {
			return 0
		}
		n, err := strconv.Atoi(v[:i])
		if err != nil {
			return 0
		}
		v = v[i:]
		unit := time.Second
		if v != "" {
			switch v[0] {
			case 's', 'S':
			case 'm', 'M':
				unit = time.Minute
			case 'h', 'H':
				unit = time.Hour
			case 'd', 'D':
				unit = 24 * time.Hour
			case 'w', 'W':
				unit = 7 * 24 * time.Hour
			default:
				return 0
			}
			v = v[1:]
		}
		total += time.Duration(n) * unit
	}
	if total <= 0 {
		return 0
	}
	return total
}

func handshakeTimeout(cfg *ssh.ClientConfig) time.Duration {
	if cfg != nil && cfg.Timeout > 0 {
		return cfg.Timeout
	}
	return defaultConnectTimeout
}

// connectAbortErr maps a finished context to the error callers should see:
// a user cancel is "canceled" (errors.Is(err, context.Canceled)), never a
// timeout, so the UI does not treat it as a failed attempt worth retrying.
func connectAbortErr(ctx context.Context, what string) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s timed out: %w", what, err)
	}
	return fmt.Errorf("%s canceled: %w", what, err)
}

// dialSSH is like ssh.Dial, but ctx cancels the connect and handshake, and
// cfg.Timeout also bounds the SSH handshake. ssh.Dial only passes Timeout to
// net.DialTimeout; NewClientConn ignores it, so a peer that accepts TCP and
// stays silent would hang the TUI forever.
func dialSSH(ctx context.Context, network, addr string, cfg *ssh.ClientConfig) (*ssh.Client, error) {
	timeout := handshakeTimeout(cfg)
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, connectAbortErr(ctx, "connection to "+addr)
		}
		return nil, err
	}
	cc, chans, reqs, err := clientConnWithTimeout(ctx, conn, addr, cfg, timeout)
	if err != nil {
		return nil, err
	}
	return newSSHClient(cc, chans, reqs), nil
}

// connKiller is implemented by transports (a ProxyCommand child) that can be
// torn down faster than a graceful Close.
type connKiller interface{ Kill() }

// clientConnWithTimeout runs NewClientConn with a handshake deadline and
// cancellation. SetDeadline is applied when the conn supports it; a watchdog
// and a context.AfterFunc still close the conn, because a ProxyJump tunnel
// (client.Dial) or a ProxyCommand pipe may ignore deadlines.
func clientConnWithTimeout(ctx context.Context, conn net.Conn, addr string, cfg *ssh.ClientConfig, timeout time.Duration) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
	if timeout <= 0 {
		timeout = defaultConnectTimeout
	}
	if ctx.Err() != nil {
		if k, ok := conn.(connKiller); ok {
			k.Kill()
		}
		_ = conn.Close()
		return nil, nil, nil, connectAbortErr(ctx, "ssh connection to "+addr)
	}
	const (
		abortTimeout  = 1
		abortCanceled = 2
	)
	var reason atomic.Int32
	abort := func(r int32) {
		reason.CompareAndSwap(0, r)
		if k, ok := conn.(connKiller); ok {
			k.Kill()
		}
		_ = conn.Close()
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	watchdog := time.AfterFunc(timeout, func() { abort(abortTimeout) })
	stopCtx := context.AfterFunc(ctx, func() { abort(abortCanceled) })

	cc, chans, reqs, err := newSSHClientConn(conn, addr, cfg)
	watchdog.Stop()
	stopCtx()

	if r := reason.Load(); r != 0 && err == nil {
		// The watchdog or cancel landed just as the handshake finished.
		_ = cc.Close()
		_ = conn.Close()
		err = errors.New("connection closed during handshake")
	}
	if err != nil {
		_ = conn.Close()
		switch {
		case reason.Load() == abortCanceled || (ctx.Err() != nil && reason.Load() == 0):
			return nil, nil, nil, connectAbortErr(ctx, "ssh connection to "+addr)
		case reason.Load() == abortTimeout || isHandshakeTimeout(err):
			return nil, nil, nil, fmt.Errorf("ssh handshake with %s timed out after %s: %w", addr, timeout, err)
		}
		return nil, nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return cc, chans, reqs, nil
}

// dialThroughClient opens a tunnel to addr through an existing jump client.
// ssh.Client.Dial has no context or timeout, so a bastion that never answers
// the channel open would hang. The open runs in a goroutine; on cancel or
// timeout the caller closes the jump client, which unblocks it, and a late
// result is closed so nothing leaks.
func dialThroughClient(ctx context.Context, c *ssh.Client, addr string, timeout time.Duration) (net.Conn, error) {
	if timeout <= 0 {
		timeout = defaultConnectTimeout
	}
	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	dial := dialViaClient // read here, not in the goroutine: the seam may be swapped by tests
	go func() {
		conn, err := dial(c, addr)
		ch <- result{conn, err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	abandon := func() {
		go func() {
			if r := <-ch; r.conn != nil {
				_ = r.conn.Close()
			}
		}()
	}
	select {
	case r := <-ch:
		return r.conn, r.err
	case <-ctx.Done():
		abandon()
		return nil, connectAbortErr(ctx, "tunnel to "+addr)
	case <-timer.C:
		abandon()
		return nil, fmt.Errorf("ssh tunnel to %s timed out after %s", addr, timeout)
	}
}

func isHandshakeTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// applyOptionsHostKeySettings extracts StrictHostKeyChecking and
// UserKnownHostsFile from ctty's own parsed Options (used when ssh -G is
// unavailable). Options are stored as newline-separated "Key value" lines.
func applyOptionsHostKeySettings(eff *effectiveHost, options string) {
	if options == "" {
		return
	}
	for _, line := range strings.Split(options, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "connecttimeout":
			if d := ParseConnectTimeout(val); d > 0 {
				eff.connectTimeout = d
			}
		case "stricthostkeychecking":
			if val != "" {
				eff.strictHostKeyChecking = val
			}
		case "userknownhostsfile":
			for _, f := range strings.Split(val, ",") {
				if f = strings.TrimSpace(f); f != "" {
					eff.userKnownHostsFiles = append(eff.userKnownHostsFiles, f)
				}
			}
		}
	}
}

// applyHostKeySettings copies the host-key verification settings resolved by
// ssh -G into eff. ssh -G prints "stricthostkeychecking ask" and the default
// known_hosts path even when the config is silent, so these values are
// authoritative whenever ssh -G ran successfully.
func applyHostKeySettings(eff *effectiveHost, g sshgResult) {
	// ssh -G prints "connecttimeout none" when unset, so it is authoritative
	// and clears a stale value from ctty's own parser.
	if g.connectTimeoutSet {
		eff.connectTimeout = g.connectTimeout
	}
	if g.strictHostKeyChecking != "" {
		eff.strictHostKeyChecking = g.strictHostKeyChecking
	}
	if len(g.userKnownHostsFiles) > 0 {
		eff.userKnownHostsFiles = g.userKnownHostsFiles
	}
}

// resolveEffectiveHost returns connection settings for hostName. When the
// system ssh client is available it uses ssh -G for full OpenSSH-compatible
// resolution (fixes issue #49: IdentityFile from Host * / merged config was
// invisible to ctty's parser-only SFTP path). On failure it falls back to
// ctty's parsed config so existing behavior is preserved.
func resolveEffectiveHost(hostName, configFile string) effectiveHost {
	h := effectiveHost{name: hostName, hostname: hostName, port: "22"}
	// Baseline from ctty's parser.
	if parsed, err := lookupParsedHost(hostName, configFile); err == nil && parsed != nil {
		if parsed.Hostname != "" {
			h.hostname = parsed.Hostname
		}
		h.user = parsed.User
		if parsed.Port != "" {
			h.port = parsed.Port
		}
		h.identityAgent = parsed.IdentityAgent
		h.proxyJump = normalizeProxyJump(parsed.ProxyJump)
		h.proxyCommand = normalizeProxyCommand(parsed.ProxyCommand)
		applyOptionsHostKeySettings(&h, parsed.Options)
		if parsed.Identity != "" {
			h.identityFiles = append(h.identityFiles, parsed.Identity)
		}
	}
	if out, err := runSSHG(hostName, configFile); err == nil {
		if g := parseSSHGOutput(string(out)); g.hostname != "" || g.user != "" || len(g.identityFiles) > 0 || g.identityAgent != "" || g.port != "" || g.proxyJump != "" || g.proxyCommandSet || g.strictHostKeyChecking != "" || len(g.userKnownHostsFiles) > 0 || g.connectTimeoutSet {
			if g.hostname != "" {
				h.hostname = g.hostname
			}
			if g.user != "" {
				h.user = g.user
			}
			if g.port != "" {
				h.port = g.port
			}
			// ssh -G reports the effective identityagent and the full
			// ordered identityfile list (including defaults).
			if g.identityAgent != "" || g.identityAgentSet {
				h.identityAgent = g.identityAgent
			}
			if len(g.identityFiles) > 0 {
				h.identityFiles = g.identityFiles
			}
			// ssh -G always prints "proxyjump none" / "proxycommand none",
			// so these also clear stale values from ctty's own parser.
			if g.proxyJump != "" {
				h.proxyJump = normalizeProxyJump(g.proxyJump)
			}
			if g.proxyCommandSet {
				h.proxyCommand = normalizeProxyCommand(g.proxyCommand)
			}
			applyHostKeySettings(&h, g)
		}
	}
	return h
}

// resolveFrom builds an effectiveHost from an already-parsed SSHHost (may be nil)
// and ssh -G output. It exists to avoid duplicating lookup in Connect paths.
func resolveFrom(parsed *config.SSHHost, hostName, configFile string) effectiveHost {
	h := effectiveHost{name: hostName, hostname: hostName, port: "22"}
	if parsed != nil {
		if parsed.Hostname != "" {
			h.hostname = parsed.Hostname
		}
		h.user = parsed.User
		if parsed.Port != "" {
			h.port = parsed.Port
		}
		h.identityAgent = parsed.IdentityAgent
		h.proxyJump = normalizeProxyJump(parsed.ProxyJump)
		h.proxyCommand = normalizeProxyCommand(parsed.ProxyCommand)
		applyOptionsHostKeySettings(&h, parsed.Options)
		if parsed.Identity != "" {
			h.identityFiles = append(h.identityFiles, parsed.Identity)
		}
	}
	if out, err := runSSHG(hostName, configFile); err == nil {
		if g := parseSSHGOutput(string(out)); g.hostname != "" || g.user != "" || len(g.identityFiles) > 0 || g.identityAgent != "" || g.port != "" || g.identityAgentSet || g.proxyJump != "" || g.proxyCommandSet || g.strictHostKeyChecking != "" || len(g.userKnownHostsFiles) > 0 || g.connectTimeoutSet {
			if g.hostname != "" {
				h.hostname = g.hostname
			}
			if g.user != "" {
				h.user = g.user
			}
			if g.port != "" {
				h.port = g.port
			}
			if g.identityAgent != "" || g.identityAgentSet {
				h.identityAgent = g.identityAgent
			}
			if len(g.identityFiles) > 0 {
				h.identityFiles = g.identityFiles
			}
			// ssh -G always prints "proxyjump none" / "proxycommand none",
			// so these also clear stale values from ctty's own parser.
			if g.proxyJump != "" {
				h.proxyJump = normalizeProxyJump(g.proxyJump)
			}
			if g.proxyCommandSet {
				h.proxyCommand = normalizeProxyCommand(g.proxyCommand)
			}
			applyHostKeySettings(&h, g)
		}
	}
	return h
}

type sshgResult struct {
	hostname              string
	user                  string
	port                  string
	identityAgent         string
	identityAgentSet      bool
	identityFiles         []string
	proxyJump             string
	proxyCommand          string
	proxyCommandSet       bool
	strictHostKeyChecking string
	userKnownHostsFiles   []string
	connectTimeout        time.Duration
	connectTimeoutSet     bool
}

// normalizeProxyJump treats OpenSSH's "none" (and ctty's own placeholder) as
// "no jump" and trims the whitespace ssh -G may leave around the value.
func normalizeProxyJump(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return ""
	}
	return v
}

// normalizeProxyCommand treats OpenSSH's "none" as "no external proxy".
func normalizeProxyCommand(v string) string {
	return normalizeProxyJump(v)
}

func parseSSHGOutput(out string) sshgResult {
	var r sshgResult
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "hostname":
			r.hostname = val
		case "user":
			r.user = val
		case "port":
			r.port = val
		case "identityagent":
			r.identityAgent = val
			r.identityAgentSet = true
		case "identityfile":
			if val != "" {
				r.identityFiles = append(r.identityFiles, val)
			}
		case "proxyjump":
			r.proxyJump = strings.TrimSpace(val)
		case "proxycommand":
			r.proxyCommand = strings.TrimSpace(val)
			r.proxyCommandSet = true
		case "connecttimeout":
			r.connectTimeout = ParseConnectTimeout(val)
			r.connectTimeoutSet = true
		case "stricthostkeychecking":
			r.strictHostKeyChecking = strings.TrimSpace(val)
		case "userknownhostsfile":
			// ssh -G prints one line per file; OpenSSH also allows a
			// comma-separated list on a single line.
			for _, f := range strings.Split(val, ",") {
				if f = strings.TrimSpace(f); f != "" {
					r.userKnownHostsFiles = append(r.userKnownHostsFiles, f)
				}
			}
		}
	}
	return r
}

func lookupParsedHost(hostName, configFile string) (*config.SSHHost, error) {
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
	for i := range hosts {
		if hosts[i].Name == hostName {
			return &hosts[i], nil
		}
	}
	return nil, fmt.Errorf("host '%s' not found in SSH config", hostName)
}

// jumpHost is one hop of a ProxyJump chain, fully resolved so it can be
// dialed without handing control to the external ssh client.
type jumpHost struct {
	name string
	eff  effectiveHost
}

// parseJumpSpec parses one "[user@]host[:port]" entry of ProxyJump.
func parseJumpSpec(spec string) (name, user, host, port string, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", "", "", "", errors.New("empty ProxyJump host")
	}
	if at := strings.LastIndex(spec, "@"); at >= 0 {
		user, spec = spec[:at], spec[at+1:]
	}
	if strings.HasPrefix(spec, "[") {
		// Bracketed IPv6 literal, optionally followed by ":port".
		end := strings.Index(spec, "]")
		if end < 0 {
			return "", "", "", "", fmt.Errorf("invalid ProxyJump host %q", spec)
		}
		host = spec[1:end]
		rest := strings.TrimSpace(spec[end+1:])
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return "", "", "", "", fmt.Errorf("invalid ProxyJump host %q", spec)
			}
			port = rest[1:]
		}
	} else {
		host = spec
		if colon := strings.LastIndex(spec, ":"); colon >= 0 {
			host, port = spec[:colon], spec[colon+1:]
		}
	}
	if host == "" {
		return "", "", "", "", fmt.Errorf("invalid ProxyJump host %q", spec)
	}
	// Leave port empty when the spec omitted it: an explicit :22 in ProxyJump
	// must not override a different Port from the jump host's SSH config.
	return host, user, host, port, nil
}

// resolveJumpChain expands a ProxyJump value into an ordered list of hops.
// A hop may itself carry ProxyJump, so nested chains are resolved recursively
// and placed before that hop. seen is seeded with the final target to catch
// loops (including a jump pointing back at the target).
func resolveJumpChain(value, configFile string, seen map[string]bool) ([]jumpHost, error) {
	value = normalizeProxyJump(value)
	if value == "" {
		return nil, nil
	}

	var chain []jumpHost
	for _, raw := range strings.Split(value, ",") {
		name, user, host, port, err := parseJumpSpec(raw)
		if err != nil {
			return nil, err
		}
		eff := resolveEffectiveHost(host, configFile)
		eff.name = name
		if user != "" {
			eff.user = user
		}
		if port != "" {
			eff.port = port
		}
		if eff.port == "" {
			eff.port = "22"
		}

		key := strings.ToLower(net.JoinHostPort(eff.hostname, eff.port))
		if seen[key] {
			return nil, fmt.Errorf("ProxyJump loop detected at %s", key)
		}
		seen[key] = true

		nested, err := resolveJumpChain(eff.proxyJump, configFile, seen)
		if err != nil {
			return nil, err
		}
		chain = append(chain, nested...)
		chain = append(chain, jumpHost{name: name, eff: eff})
	}
	if len(chain) > 10 {
		return nil, fmt.Errorf("ProxyJump chain too long (%d hops)", len(chain))
	}
	return chain, nil
}

// jumpAuthConfig builds the SSH config for a jump host. Saved credentials are
// looked up by the jump host's own name; an explicitly supplied password is a
// last resort, matching how OpenSSH prompts for each hop.
func jumpAuthConfig(hop jumpHost, password, passphrase string) (*ssh.ClientConfig, func(), error) {
	methods, releaseAgent, err := getAuthMethods(hop.eff, passphrase)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := buildSSHConfig(hop.name, hop.eff, methods)
	if err != nil {
		if releaseAgent != nil {
			releaseAgent()
		}
		return nil, nil, err
	}

	if password == "" {
		if saved, ok := credential.GetPassword(hop.name); ok {
			password = saved
		}
	}
	if password != "" {
		cfg.Auth = append(cfg.Auth,
			ssh.Password(password),
			ssh.KeyboardInteractive(func(name, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = password
				}
				return answers, nil
			}),
		)
	}
	return cfg, releaseAgent, nil
}

// dialViaJumpHosts dials each hop in turn and returns a client connected to
// the final target plus the jump clients that must outlive that connection.
func dialViaJumpHosts(ctx context.Context, jumps []jumpHost, targetAddr string, targetCfg *ssh.ClientConfig, password, passphrase string) (*ssh.Client, []*ssh.Client, error) {
	var jumpClients []*ssh.Client
	closeJumps := func() {
		for _, c := range jumpClients {
			_ = c.Close()
		}
	}

	for _, hop := range jumps {
		hop.eff = applyConnectTimeoutOverride(ctx, hop.eff)
		cfg, releaseAgent, err := jumpAuthConfig(hop, password, passphrase)
		if err != nil {
			closeJumps()
			return nil, nil, fmt.Errorf("failed to build SSH config for ProxyJump host %s: %w", hop.name, err)
		}

		addr := net.JoinHostPort(hop.eff.hostname, hop.eff.port)
		var client *ssh.Client
		if len(jumpClients) == 0 {
			client, err = sshDial(ctx, "tcp", addr, cfg)
		} else {
			var conn net.Conn
			conn, err = dialThroughClient(ctx, jumpClients[len(jumpClients)-1], addr, handshakeTimeout(cfg))
			if err == nil {
				var cc ssh.Conn
				var chans <-chan ssh.NewChannel
				var reqs <-chan *ssh.Request
				cc, chans, reqs, err = clientConnWithTimeout(ctx, conn, addr, cfg, handshakeTimeout(cfg))
				if err == nil {
					client = newSSHClient(cc, chans, reqs)
				} else {
					_ = conn.Close()
				}
			}
		}
		if releaseAgent != nil {
			releaseAgent()
		}
		if err != nil {
			closeJumps()
			return nil, nil, jumpConnectError(hop.name, addr, err)
		}
		jumpClients = append(jumpClients, client)
	}

	if len(jumpClients) == 0 {
		client, err := sshDial(ctx, "tcp", targetAddr, targetCfg)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to connect to %s: %w", targetAddr, err)
		}
		return client, nil, nil
	}

	conn, err := dialThroughClient(ctx, jumpClients[len(jumpClients)-1], targetAddr, handshakeTimeout(targetCfg))
	if err != nil {
		closeJumps()
		return nil, nil, fmt.Errorf("failed to connect to %s through ProxyJump: %w", targetAddr, err)
	}
	cc, chans, reqs, err := clientConnWithTimeout(ctx, conn, targetAddr, targetCfg, handshakeTimeout(targetCfg))
	if err != nil {
		_ = conn.Close()
		closeJumps()
		return nil, nil, fmt.Errorf("failed to connect to %s through ProxyJump: %w", targetAddr, err)
	}
	return newSSHClient(cc, chans, reqs), jumpClients, nil
}

// proxyAddr is a placeholder net.Addr for a ProxyCommand backed connection.
// ssh.NewClientConn needs net.Conn; the child process has no meaningful local
// or remote socket address of its own.
type proxyAddr struct{}

func (proxyAddr) Network() string { return "proxycommand" }
func (proxyAddr) String() string  { return "proxycommand" }

// lockedBuffer collects a child's stderr safely: exec writes to it from its
// own goroutine while the dial path may read it on handshake failure.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// proxyCommandConn adapts a ProxyCommand child process's stdin/stdout into a
// net.Conn so the SSH handshake and transport run over the external command.
type proxyCommandConn struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *lockedBuffer
	once   sync.Once
}

func (c *proxyCommandConn) Read(p []byte) (int, error)  { return c.stdout.Read(p) }
func (c *proxyCommandConn) Write(p []byte) (int, error) { return c.stdin.Write(p) }
func (c *proxyCommandConn) LocalAddr() net.Addr         { return proxyAddr{} }
func (c *proxyCommandConn) RemoteAddr() net.Addr        { return proxyAddr{} }

// Pipes have no deadline support; the handshake timeout is enforced by a
// watchdog in dialViaProxyCommand instead.
func (c *proxyCommandConn) SetDeadline(time.Time) error      { return nil }
func (c *proxyCommandConn) SetReadDeadline(time.Time) error  { return nil }
func (c *proxyCommandConn) SetWriteDeadline(time.Time) error { return nil }

// Kill terminates the child immediately so a cancelled or timed-out
// handshake does not wait for the graceful 2s shutdown in Close.
func (c *proxyCommandConn) Kill() {
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
}

func (c *proxyCommandConn) Close() error {
	var err error
	c.once.Do(func() {
		// Closing stdin signals EOF to the child (ssh -W exits cleanly).
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		if c.stdout != nil {
			_ = c.stdout.Close()
		}
		if c.cmd == nil || c.cmd.Process == nil {
			return
		}
		done := make(chan error, 1)
		go func() { done <- c.cmd.Wait() }()
		select {
		case e := <-done:
			// A proxy killed by us is an expected shutdown, not an error.
			var exitErr *exec.ExitError
			if !errors.As(e, &exitErr) {
				err = e
			}
		case <-time.After(2 * time.Second):
			_ = c.cmd.Process.Kill()
			<-done
		}
	})
	return err
}

// expandProxyCommand expands the OpenSSH tokens supported in ProxyCommand:
// %h target hostname, %p port, %r remote user, %n original alias,
// %C hostname:port:user, and %% a literal percent. strings.NewReplacer does
// a single pass, so a %%h from config stays literal %h.
func expandProxyCommand(command string, eff effectiveHost, hostName string) string {
	r := strings.NewReplacer(
		"%%", "%",
		"%h", eff.hostname,
		"%p", eff.port,
		"%r", getUser(eff),
		"%n", hostName,
		"%C", net.JoinHostPort(eff.hostname, eff.port)+":"+getUser(eff),
	)
	return r.Replace(command)
}

// startProxyCommand launches command through a shell the same way OpenSSH
// does (/bin/sh -c, or cmd.exe /c on Windows) and returns a net.Conn backed
// by its stdin/stdout. It is a var so tests can exercise the dial path
// without spawning a real process.
var startProxyCommand = func(command string, eff effectiveHost, hostName string) (*proxyCommandConn, error) {
	expanded := expandProxyCommand(command, eff, hostName)

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		shell := os.Getenv("COMSPEC")
		if shell == "" {
			shell = "cmd.exe"
		}
		cmd = exec.Command(shell, "/c", expanded)
	} else {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		cmd = exec.Command(shell, "-c", expanded)
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	return &proxyCommandConn{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}

// dialViaProxyCommand establishes the SSH client over an external
// ProxyCommand. The child process is returned so the caller can keep it
// alive for the whole SFTP session.
func dialViaProxyCommand(ctx context.Context, eff effectiveHost, hostName string, cfg *ssh.ClientConfig) (*ssh.Client, *proxyCommandConn, error) {
	if ctx.Err() != nil {
		return nil, nil, connectAbortErr(ctx, "ProxyCommand for "+hostName)
	}
	pc, err := startProxyCommand(eff.proxyCommand, eff, hostName)
	if err != nil {
		return nil, nil, &ProxySetupError{Host: "ProxyCommand", Err: fmt.Errorf("failed to start ProxyCommand for %s: %w", hostName, err)}
	}

	addr := net.JoinHostPort(eff.hostname, eff.port)
	// NewClientConn has no Timeout of its own; a stalled proxy must not hang
	// the TUI forever. clientConnWithTimeout sets a deadline when the
	// transport supports it and always runs a watchdog Close.
	cc, chans, reqs, err := clientConnWithTimeout(ctx, pc, addr, cfg, handshakeTimeout(cfg))
	if err != nil {
		detail := pc.stderr.String()
		_ = pc.Close()
		if detail != "" {
			return nil, nil, fmt.Errorf("failed to connect to %s via ProxyCommand: %w (command output: %s)", addr, err, strings.TrimSpace(detail))
		}
		return nil, nil, fmt.Errorf("failed to connect to %s via ProxyCommand: %w", addr, err)
	}
	return newSSHClient(cc, chans, reqs), pc, nil
}

// ProxySetupError marks a failure in the proxy chain itself (a ProxyJump
// host, or starting the ProxyCommand), as opposed to authenticating to the
// final target. The UI uses this distinction so a bastion's
// "unable to authenticate" is not mistaken for a request for the target
// host's password — that would show a password prompt and then fail again.
type ProxySetupError struct {
	Host string
	Err  error
}

func (e *ProxySetupError) Error() string { return e.Err.Error() }
func (e *ProxySetupError) Unwrap() error { return e.Err }

// IsProxySetupError reports whether err is or wraps a ProxySetupError.
func IsProxySetupError(err error) bool {
	var e *ProxySetupError
	return errors.As(err, &e)
}

// jumpConnectError wraps a jump-host dial failure with a concise message.
// An authentication failure here concerns the jump host, not the target, so
// the raw "unable to authenticate ... no supported methods remain" chain is
// replaced with a short hint that cannot trigger a target-password prompt.
func jumpConnectError(name, addr string, err error) error {
	detail := err.Error()
	if strings.Contains(detail, "unable to authenticate") || strings.Contains(detail, "no supported methods") {
		detail = "authentication failed (check the jump host's saved credentials or identity file)"
	}
	// Keep the chain for cancel and timeout so errors.Is(err, context.Canceled)
	// still works and the UI never mistakes a cancel for a failed login.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &ProxySetupError{Host: name, Err: fmt.Errorf("ProxyJump host %s (%s): %w", name, addr, err)}
	}
	return &ProxySetupError{Host: name, Err: fmt.Errorf("ProxyJump host %s (%s): %s", name, addr, detail)}
}

// PassphraseRequiredError is returned when an identity file is encrypted
// and no passphrase was provided to decrypt it.
type PassphraseRequiredError struct {
	Path string
}

func (e *PassphraseRequiredError) Error() string {
	return fmt.Sprintf("private key %s is encrypted and requires a passphrase", e.Path)
}

// IsPassphraseRequired reports whether err is or wraps a PassphraseRequiredError.
func IsPassphraseRequired(err error) bool {
	var e *PassphraseRequiredError
	return errors.As(err, &e)
}

// Connect establishes an SSH connection to the given host and returns an SFTPClient.
// It resolves effective SSH settings (ssh -G when available) so IdentityFile
// entries from Host * / merged config work the same as interactive ssh.
func Connect(ctx context.Context, hostName string, configFile string) (*SFTPClient, error) {
	return ConnectWithAuth(ctx, hostName, configFile, "", "")
}

// ConnectWithPassword connects to the host using publickey + password auth.
// password can be empty to try publickey only, or a password to try
// keyboard-interactive + password auth as fallback.
func ConnectWithPassword(ctx context.Context, hostName string, configFile string, password string) (*SFTPClient, error) {
	return ConnectWithAuth(ctx, hostName, configFile, password, "")
}

// ConnectWithAuth is like ConnectWithPassword but also accepts a passphrase
// for encrypted identity files. passphrase may be empty when the key is
// unencrypted or will be provided by an SSH agent.
//
// ctx cancels the TCP connect, the SSH handshake (including ProxyJump hops and
// a ProxyCommand child); the returned error then satisfies
// errors.Is(err, context.Canceled). The connect timeout comes from the host's
// ConnectTimeout (default 15s) unless ctx carries WithConnectTimeout.
func ConnectWithAuth(ctx context.Context, hostName, configFile, password, passphrase string) (*SFTPClient, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, connectAbortErr(ctx, "connection to "+hostName)
	}
	parsed, parsedErr := lookupParsedHost(hostName, configFile)
	_, sshgErr := runSSHG(hostName, configFile)
	if parsedErr != nil && sshgErr != nil {
		return nil, fmt.Errorf("host '%s' not found in SSH config", hostName)
	}
	eff := applyConnectTimeoutOverride(ctx, resolveFrom(parsed, hostName, configFile))

	authMethods, releaseAgent, err := getAuthMethods(eff, passphrase)
	if err != nil {
		return nil, fmt.Errorf("failed to load SSH auth methods: %w", err)
	}
	// Authentication finishes during ssh.Dial, so the agent connection backing
	// the cached signers can only be released afterwards.
	if releaseAgent != nil {
		defer releaseAgent()
	}

	sshConfig, err := buildSSHConfig(hostName, eff, authMethods)
	if err != nil {
		return nil, fmt.Errorf("failed to build SSH config: %w", err)
	}

	// If password not passed explicitly, check credential store
	if password == "" {
		if saved, ok := credential.GetPassword(hostName); ok && saved != "" {
			password = saved
		}
	}

	// Add password auth if provided
	if password != "" {
		sshConfig.Auth = append(sshConfig.Auth,
			ssh.Password(password),
			ssh.KeyboardInteractive(func(name, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = password
				}
				return answers, nil
			}),
		)
	}

	addr := net.JoinHostPort(eff.hostname, eff.port)

	// Proxy settings used to be ignored here: the direct ssh.Dial tried to
	// reach the (often private) target address and failed on Windows with
	// "connectex: No connection could be made...". Resolve the effective
	// ProxyJump / ProxyCommand before dialing the final host. As in OpenSSH,
	// ProxyJump wins when both are configured (ssh -G prints ProxyCommand as
	// an expanded ProxyJump, so honoring both would dial twice).
	var sshClient *ssh.Client
	var jumpClients []*ssh.Client
	var proxyCmd *proxyCommandConn

	seen := map[string]bool{strings.ToLower(addr): true}
	jumps, err := resolveJumpChain(eff.proxyJump, configFile, seen)
	if err != nil {
		return nil, &ProxySetupError{Host: hostName, Err: fmt.Errorf("failed to resolve ProxyJump for %s: %w", hostName, err)}
	}
	switch {
	case len(jumps) > 0:
		sshClient, jumpClients, err = dialViaJumpHosts(ctx, jumps, addr, sshConfig, password, passphrase)
	case normalizeProxyCommand(eff.proxyCommand) != "":
		sshClient, proxyCmd, err = dialViaProxyCommand(ctx, eff, hostName, sshConfig)
	default:
		sshClient, err = sshDial(ctx, "tcp", addr, sshConfig)
	}
	if err != nil {
		return nil, err
	}

	return &SFTPClient{
		sshClient:   sshClient,
		jumpClients: jumpClients,
		proxyCmd:    proxyCmd,
		host:        config.SSHHost{Name: hostName, Hostname: eff.hostname, User: eff.user, Port: eff.port},
		configFile:  configFile,
	}, nil
}

// knownHostsPathsFor returns the effective known_hosts files for eff. An
// explicit UserKnownHostsFile replaces the default; OpenSSH's /dev/null (or
// Windows NUL) is kept so StrictHostKeyChecking=no still works as documented.
func knownHostsPathsFor(eff effectiveHost) ([]string, error) {
	if len(eff.userKnownHostsFiles) == 0 {
		p, err := defaultKnownHostsPath()
		if err != nil {
			return nil, err
		}
		return []string{p}, nil
	}
	paths := make([]string, 0, len(eff.userKnownHostsFiles))
	for _, p := range eff.userKnownHostsFiles {
		if p == "" {
			continue
		}
		paths = append(paths, expandPath(p))
	}
	return paths, nil
}

// isNullDevice reports whether a known_hosts path discards all writes.
func isNullDevice(p string) bool {
	p = strings.ToLower(filepath.Base(p))
	return p == "nul" || p == "/dev/null" || p == "null"
}

// verifyOnlyCallback builds a read-only known_hosts callback across all
// configured files: an unknown or changed key is rejected, nothing is
// appended. Used for StrictHostKeyChecking=yes/ask (ask cannot prompt in a
// non-interactive TUI, so it is treated as yes).
func verifyOnlyCallback(paths []string) (ssh.HostKeyCallback, error) {
	verifiers := make([]ssh.HostKeyCallback, 0, len(paths))
	for _, p := range paths {
		if isNullDevice(p) {
			continue
		}
		v, err := knownHostsVerifier(p)
		if err != nil {
			return nil, fmt.Errorf("parse known_hosts %s: %w", p, err)
		}
		verifiers = append(verifiers, v)
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		var unknown *knownhosts.KeyError
		for _, v := range verifiers {
			err := v(hostname, remote, key)
			if err == nil {
				return nil
			}
			var keyErr *knownhosts.KeyError
			if errors.As(err, &keyErr) && len(keyErr.Want) == 0 {
				unknown = keyErr
				continue
			}
			return fmt.Errorf("verify host key for %s: %w", hostname, err)
		}
		if unknown != nil {
			return unknown
		}
		return &knownhosts.KeyError{}
	}, nil
}

// buildSSHConfig creates an *ssh.ClientConfig from resolved host settings.
func buildSSHConfig(hostName string, eff effectiveHost, authMethods []ssh.AuthMethod) (*ssh.ClientConfig, error) {
	paths, err := knownHostsPathsFor(eff)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare host key verification: %w", err)
	}

	var knownHostsCallback ssh.HostKeyCallback
	switch strings.ToLower(eff.strictHostKeyChecking) {
	case "no", "off":
		// Explicit opt-out: skip verification entirely.
		knownHostsCallback = ssh.InsecureIgnoreHostKey()
	case "yes":
		// Explicit strict mode: reject unknown keys, never write known_hosts.
		knownHostsCallback, err = verifyOnlyCallback(paths)
		if err != nil {
			return nil, fmt.Errorf("failed to prepare host key verification: %w", err)
		}
	default:
		// OpenSSH's default is "ask", which cannot prompt in a TUI. ctty has
		// always used accept-new (TOFU) for that case, so "ask", "accept-new"
		// and an unset value all keep that behavior: check every configured
		// file and append new keys to the first one.
		knownHostsCallback, err = acceptNewHostKeyCallbackMulti(paths, paths[0])
		if err != nil {
			return nil, fmt.Errorf("failed to prepare host key verification: %w", err)
		}
	}

	dialAddr := net.JoinHostPort(eff.hostname, eff.port)
	algoAddrs := []string{dialAddr}
	// Also consider the Host alias: OpenSSH may have recorded keys under either name.
	if hostName != "" && hostName != eff.hostname {
		algoAddrs = append(algoAddrs, net.JoinHostPort(hostName, eff.port))
	}

	cfg := &ssh.ClientConfig{
		User:              getUser(eff),
		Auth:              authMethods,
		HostKeyCallback:   knownHostsCallback,
		HostKeyAlgorithms: hostKeyAlgorithmsFromPaths(paths, algoAddrs...),
		Timeout:           eff.timeoutOrDefault(),
	}

	return cfg, nil
}

func getUser(eff effectiveHost) string {
	if eff.user != "" {
		return eff.user
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "root"
}

// agentAddr returns the SSH agent endpoint to dial, or "" if the agent is
// disabled. IdentityAgent takes precedence over SSH_AUTH_SOCK (OpenSSH).
// On Windows, when both are unset, this falls back to the OpenSSH named pipe.
func agentAddr(identityAgent string) string {
	if identityAgent == "none" {
		return ""
	}
	socket := identityAgent
	if socket == "" || socket == "SSH_AUTH_SOCK" {
		socket = os.Getenv("SSH_AUTH_SOCK")
	} else {
		socket = expandPath(socket)
	}
	if socket == "" {
		socket = defaultSSHAgentAddr()
	}
	return socket
}

// getAuthMethods returns SSH auth methods from the SSH agent and identity
// files, plus a releaseAgent function (nil when no agent connection was
// opened). eff.identityFiles is the effective ordered list (from ssh -G when
// available, so Host * defaults and multiple IdentityFile entries are honored).
//
// Encrypted keys require passphrase; missing files are skipped (ssh -G lists
// default key paths even when they do not exist). Other load/parse failures
// are returned when no usable method was found, so callers can show a real
// error instead of falling through to a server-password prompt.
func getAuthMethods(eff effectiveHost, passphrase string) ([]ssh.AuthMethod, func(), error) {
	var methods []ssh.AuthMethod
	var releaseAgent func()

	if socket := agentAddr(eff.identityAgent); socket != "" {
		conn, err := dialAgent(socket)
		if err == nil {
			agentClient := agent.NewClient(conn)
			signers, err := agentClient.Signers()
			if err == nil && len(signers) > 0 {
				// Use cached signers instead of PublicKeysCallback to avoid
				// re-dialing the agent on every auth attempt (which can hang).
				methods = append(methods, ssh.PublicKeys(signers...))
				var once sync.Once
				releaseAgent = func() { once.Do(func() { _ = conn.Close() }) }
			} else {
				_ = conn.Close()
			}
		}
	}

	// Try identity files from effective config (deduplicated, in order).
	seen := make(map[string]bool)
	var loadErrs []error
	var passErr *PassphraseRequiredError
	addKey := func(path string) {
		keyPath := expandPath(path)
		if keyPath == "" || seen[keyPath] {
			return
		}
		seen[keyPath] = true
		signer, err := loadIdentitySigner(keyPath, passphrase)
		if err != nil {
			if os.IsNotExist(err) {
				return
			}
			var pe *PassphraseRequiredError
			if errors.As(err, &pe) {
				if passErr == nil {
					passErr = pe
				}
				return
			}
			loadErrs = append(loadErrs, err)
			return
		}
		if signer != nil {
			methods = append(methods, ssh.PublicKeys(signer))
		}
	}
	for _, id := range eff.identityFiles {
		addKey(id)
	}
	// Fallback defaults when no effective identity list was resolved.
	if len(eff.identityFiles) == 0 {
		if homeDir, err := os.UserHomeDir(); err == nil {
			for _, name := range []string{"id_ed25519", "id_rsa", "id_ecdsa", "id_dsa"} {
				addKey(filepath.Join(homeDir, ".ssh", name))
			}
		}
	}

	if len(methods) > 0 {
		return methods, releaseAgent, nil
	}
	if releaseAgent != nil {
		releaseAgent()
	}
	if passErr != nil {
		return nil, nil, passErr
	}
	if len(loadErrs) > 0 {
		return nil, nil, errors.Join(loadErrs...)
	}
	// Don't return error if no methods found — password auth might be used
	return methods, nil, nil
}

func loadIdentitySigner(keyPath, passphrase string) (ssh.Signer, error) {
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err == nil {
		return signer, nil
	}
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return nil, fmt.Errorf("parse identity file %s: %w", keyPath, err)
	}
	if passphrase == "" {
		return nil, &PassphraseRequiredError{Path: keyPath}
	}
	signer, err = ssh.ParsePrivateKeyWithPassphrase(key, []byte(passphrase))
	if err != nil {
		return nil, fmt.Errorf("decrypt identity file %s: %w", keyPath, err)
	}
	return signer, nil
}

var knownHostsMu sync.Mutex

func defaultKnownHostsPath() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(homeDir, ".ssh", "known_hosts"), nil
}

// getHostKeyCallback returns an accept-new known_hosts callback. Unknown keys
// are recorded on first use; a changed key is rejected on later connections.
func getHostKeyCallback() (ssh.HostKeyCallback, error) {
	knownHostsPath, err := defaultKnownHostsPath()
	if err != nil {
		return nil, err
	}
	return acceptNewHostKeyCallback(knownHostsPath)
}

var (
	probeHostKeyOnce sync.Once
	probeHostKey     ssh.PublicKey
)

func hostKeyProbeKey() ssh.PublicKey {
	probeHostKeyOnce.Do(func() {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			panic(err)
		}
		key, err := ssh.NewPublicKey(pub)
		if err != nil {
			panic(err)
		}
		probeHostKey = key
	})
	return probeHostKey
}

// hostKeyAlgorithms returns preferred host key algorithms for dial targets that
// already appear in known_hosts. This mirrors OpenSSH: prefer key types we
// already trust so the server does not present a different type that would
// look like a mismatch (golang/go#29286).
func hostKeyAlgorithms(knownHostsPath string, addrs ...string) []string {
	return hostKeyAlgorithmsFromPaths([]string{knownHostsPath}, addrs...)
}

// hostKeyAlgorithmsFromPaths is hostKeyAlgorithms across multiple known_hosts
// files, matching the effective UserKnownHostsFile list.
func hostKeyAlgorithmsFromPaths(paths []string, addrs ...string) []string {
	verify, err := verifyOnlyCallback(paths)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var algos []string
	add := func(algo string) {
		if _, ok := seen[algo]; ok {
			return
		}
		seen[algo] = struct{}{}
		algos = append(algos, algo)
	}
	probe := hostKeyProbeKey()
	for _, addr := range addrs {
		if addr == "" {
			continue
		}
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			continue
		}
		remote := &net.TCPAddr{IP: net.IPv4zero, Port: 0}
		if p, err := strconv.Atoi(port); err == nil {
			remote.Port = p
		}
		err = verify(addr, remote, probe)
		var keyErr *knownhosts.KeyError
		if !errors.As(err, &keyErr) || len(keyErr.Want) == 0 {
			continue
		}
		for _, known := range keyErr.Want {
			typ := known.Key.Type()
			if typ == ssh.KeyAlgoRSA {
				// RSA host keys may be signed with SHA-2 algorithms.
				add(ssh.KeyAlgoRSASHA512)
				add(ssh.KeyAlgoRSASHA256)
			}
			add(typ)
		}
	}
	return algos
}

func acceptNewHostKeyCallback(knownHostsPath string) (ssh.HostKeyCallback, error) {
	// Read-only setup: do not create, append, or chmod here. Already-trusted
	// hosts must verify even when ~/.ssh is not writable.
	verify, err := knownHostsVerifier(knownHostsPath)
	if err != nil {
		return nil, fmt.Errorf("parse known_hosts: %w", err)
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if err := verify(hostname, remote, key); err == nil {
			return nil
		} else if !isUnknownHostKey(err) {
			return fmt.Errorf("verify host key for %s: %w", hostname, err)
		}

		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()

		// Re-read while holding the append lock. Another connection may have
		// recorded this host after this callback captured its initial snapshot.
		current, err := knownHostsVerifier(knownHostsPath)
		if err != nil {
			return fmt.Errorf("reload known_hosts: %w", err)
		}
		if err := current(hostname, remote, key); err == nil {
			return nil
		} else if !isUnknownHostKey(err) {
			return fmt.Errorf("verify host key for %s: %w", hostname, err)
		}

		return appendKnownHost(knownHostsPath, hostname, key)
	}, nil
}

// acceptNewHostKeyCallbackMulti is accept-new across several known_hosts
// files: the key is checked against all of them, and a new key is appended to
// appendTo (the first configured file). Null devices are only checked, never
// written.
func acceptNewHostKeyCallbackMulti(paths []string, appendTo string) (ssh.HostKeyCallback, error) {
	check, err := verifyOnlyCallback(paths)
	if err != nil {
		return nil, err
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if err := check(hostname, remote, key); err == nil {
			return nil
		} else if !isUnknownHostKey(err) {
			return err
		}
		if isNullDevice(appendTo) {
			return nil // /dev/null: accept without recording, like OpenSSH.
		}
		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()
		// Re-check under the lock (another connection may have recorded it).
		current, err := verifyOnlyCallback(paths)
		if err != nil {
			return err
		}
		if err := current(hostname, remote, key); err == nil {
			return nil
		} else if !isUnknownHostKey(err) {
			return err
		}
		return appendKnownHost(appendTo, hostname, key)
	}, nil
}

// knownHostsVerifier returns a callback that checks known_hosts without writing.
// A missing file is treated as "no known keys" so accept-new can append later.
func knownHostsVerifier(knownHostsPath string) (ssh.HostKeyCallback, error) {
	_, err := os.Stat(knownHostsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			return &knownhosts.KeyError{}
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return knownhosts.New(knownHostsPath)
}

func appendKnownHost(knownHostsPath, hostname string, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(knownHostsPath), 0o700); err != nil {
		return fmt.Errorf("create known_hosts directory: %w", err)
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
	file, err := os.OpenFile(knownHostsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("append known_hosts: %w", err)
	}
	if _, err := fmt.Fprintln(file, line); err != nil {
		_ = file.Close()
		return fmt.Errorf("write known_hosts: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync known_hosts: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close known_hosts: %w", err)
	}
	// Best-effort: do not fail TOFU solely because chmod is denied after a successful write.
	_ = os.Chmod(knownHostsPath, 0o600)
	return nil
}

func isUnknownHostKey(err error) bool {
	var keyErr *knownhosts.KeyError
	return errors.As(err, &keyErr) && len(keyErr.Want) == 0
}

func expandPath(path string) string {
	path = strings.Trim(path, `"'`)
	if strings.HasPrefix(path, "~/") {
		homeDir, _ := os.UserHomeDir()
		return filepath.Join(homeDir, path[2:])
	}
	if path == "~" {
		homeDir, _ := os.UserHomeDir()
		return homeDir
	}
	return path
}

// Close closes the SFTP session and the underlying SSH connection.
func (c *SFTPClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	if c.sftp != nil {
		err = c.sftp.Close()
		c.sftp = nil
	}
	if c.sshClient != nil {
		if e := c.sshClient.Close(); e != nil && err == nil {
			err = e
		}
		c.sshClient = nil
	}
	// Jump hosts are only needed while the target connection is alive.
	for _, jump := range c.jumpClients {
		if e := jump.Close(); e != nil && err == nil {
			err = e
		}
	}
	c.jumpClients = nil
	// Reap the ProxyCommand child last: closing it first would drop the SSH
	// transport while sftp.Close() is still flushing.
	if c.proxyCmd != nil {
		if e := c.proxyCmd.Close(); e != nil && err == nil {
			err = e
		}
		c.proxyCmd = nil
	}
	return err
}

// HostName returns the name of the connected host.
func (c *SFTPClient) HostName() string {
	return c.host.Name
}

// ----- SFTP operations using the scp/sftp subsystem over the SSH connection -----

// runSFTPCommand runs a command on the remote host via the SSH session
// and returns its output. Used as a lightweight alternative to the SFTP subsystem.
// Actually, we'll use the SFTP subsystem directly via github.com/pkg/sftp.

func (c *SFTPClient) getSession() (*sftpWrapper, error) {
	if c.sftp != nil {
		return c.sftp, nil
	}
	sc, err := sftpNewClient(c.sshClient)
	if err != nil {
		return nil, fmt.Errorf("failed to start SFTP subsystem: %w", err)
	}
	c.sftp = sc
	return sc, nil
}

func (c *SFTPClient) withSession(fn func(*sftpWrapper) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	sc, err := c.getSession()
	if err != nil {
		return err
	}
	return fn(sc)
}

// sessionForTransfer grabs the shared session without holding mu across the
// whole transfer: a stalled server must not block Close() or browser listings.
func (c *SFTPClient) sessionForTransfer() (*sftpWrapper, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getSession()
}

// wakeOnCancel closes the SFTP subsystem when ctx is cancelled. Closing its
// channel is what actually wakes a blocked Open/Read/Write — polling ctx.Done()
// in the copy loop alone cannot interrupt a network call. The returned stop
// function ends the watcher on normal completion; forget drops the closed
// subsystem so the next operation opens a fresh one.
func (c *SFTPClient) wakeOnCancel(ctx context.Context, sc *sftpWrapper) (func(), func()) {
	stop := make(chan struct{})
	var once sync.Once
	end := func() { once.Do(func() { close(stop) }) }
	go func() {
		select {
		case <-ctx.Done():
			// A transfer that finished at the same instant must not lose its
			// perfectly healthy subsystem.
			select {
			case <-stop:
				return
			default:
			}
			c.mu.Lock()
			active := c.sftp
			c.mu.Unlock()
			if active == sc {
				_ = sc.Close()
			}
		case <-stop:
		}
	}()
	forget := func() {
		if ctx.Err() == nil {
			return
		}
		c.mu.Lock()
		if c.sftp == sc {
			c.sftp = nil
		}
		c.mu.Unlock()
	}
	return end, forget
}

// transferError reports cancellation instead of the EOF/error caused by
// closing the subsystem to wake a blocked transfer.
func transferError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// ListDir lists the contents of a remote directory.
func (c *SFTPClient) ListDir(path string) ([]RemoteEntry, error) {
	var result []RemoteEntry
	err := c.withSession(func(sc *sftpWrapper) error {
		entries, err := sc.ReadDir(path)
		if err != nil {
			return fmt.Errorf("failed to read directory %s: %w", path, err)
		}
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			result = append(result, RemoteEntry{
				Name:     entry.Name(),
				IsDir:    entry.IsDir(),
				Size:     info.Size(),
				ModTime:  info.ModTime(),
				Mode:     info.Mode().String(),
				LongName: formatLongEntry(entry),
			})
		}
		return nil
	})
	return result, err
}

// Download downloads a remote file to a local path.
func (c *SFTPClient) Download(remotePath, localPath string) error {
	return c.DownloadWithProgress(remotePath, localPath, nil)
}

// DownloadWithProgress downloads a remote file with a progress callback.
// The callback receives bytes downloaded and total size.
func (c *SFTPClient) DownloadWithProgress(remotePath, localPath string, progress func(downloaded, total int64)) error {
	return c.DownloadWithProgressCtx(context.Background(), remotePath, localPath, progress)
}

// DownloadWithProgressCtx is like DownloadWithProgress but accepts a context for cancellation.
func (c *SFTPClient) DownloadWithProgressCtx(ctx context.Context, remotePath, localPath string, progress func(downloaded, total int64)) error {
	sc, err := c.sessionForTransfer()
	if err != nil {
		return err
	}
	stopWakeup, forget := c.wakeOnCancel(ctx, sc)
	defer stopWakeup()
	defer forget()

	remoteFile, err := sc.Open(remotePath)
	if err != nil {
		return transferError(ctx, fmt.Errorf("failed to open remote file %s: %w", remotePath, err))
	}
	defer remoteFile.Close()

	stat, err := remoteFile.Stat()
	if err != nil {
		return transferError(ctx, fmt.Errorf("failed to stat remote file: %w", err))
	}
	totalSize := stat.Size()

	// Write to a sibling temp file first: a cancelled or interrupted transfer
	// must never leave a truncated file at the destination path.
	tmpPath := fmt.Sprintf("%s.ctty-%d-%d.tmp", localPath, os.Getpid(), time.Now().UnixNano())
	localFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("failed to create local file %s: %w", tmpPath, err)
	}
	committed := false
	defer func() {
		_ = localFile.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	buf := make([]byte, 32*1024)
	var downloaded int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, err := remoteFile.Read(buf)
		if n > 0 {
			if _, werr := localFile.Write(buf[:n]); werr != nil {
				return werr
			}
			downloaded += int64(n)
			if progress != nil {
				progress(downloaded, totalSize)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return transferError(ctx, err)
		}
	}
	if err := localFile.Close(); err != nil {
		return fmt.Errorf("failed to flush local file: %w", err)
	}
	// The remote Stat size is an independent figure from the read stream: a
	// file that shrank mid-transfer (or a server that closed early with a
	// clean EOF) would otherwise be committed as a complete file. Every other
	// download path (FTP/S3/WebDAV) verifies the byte count before renaming;
	// do the same here. totalSize came from remoteFile.Stat(), not from the
	// stream, so a proxy/server cannot make a truncated body agree with it.
	// The deferred cleanup removes the staged file when committed is still
	// false, so a short read never leaves anything at the destination.
	if downloaded != totalSize {
		return fmt.Errorf("sftp download incomplete: got %d bytes, expected %d", downloaded, totalSize)
	}
	// Metadata is best-effort; data integrity takes priority.
	if mode := stat.Mode().Perm(); mode != 0 {
		_ = os.Chmod(tmpPath, mode)
	}
	if mtime := stat.ModTime(); !mtime.IsZero() {
		_ = os.Chtimes(tmpPath, mtime, mtime)
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		return fmt.Errorf("failed to replace local file %s: %w", localPath, err)
	}
	committed = true
	return nil
}

// UploadWithProgress uploads a local file with a progress callback.
func (c *SFTPClient) UploadWithProgress(localPath, remotePath string, progress func(uploaded, total int64)) error {
	return c.UploadWithProgressCtx(context.Background(), localPath, remotePath, progress)
}

// UploadWithProgressCtx is like UploadWithProgress but accepts a context for cancellation.
func (c *SFTPClient) UploadWithProgressCtx(ctx context.Context, localPath, remotePath string, progress func(uploaded, total int64)) error {
	sc, err := c.sessionForTransfer()
	if err != nil {
		return err
	}
	stopWakeup, forget := c.wakeOnCancel(ctx, sc)
	defer stopWakeup()
	defer forget()

	localFile, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("failed to open local file %s: %w", localPath, err)
	}
	defer localFile.Close()

	stat, err := localFile.Stat()
	if err != nil {
		return fmt.Errorf("failed to stat local file: %w", err)
	}
	totalSize := stat.Size()

	// Upload to a temporary remote path and rename on success, so a failed
	// transfer never leaves a half-written file at the real destination.
	tmpRemote := fmt.Sprintf("%s.ctty-%d-%d.tmp", remotePath, os.Getpid(), time.Now().UnixNano())
	remoteFile, err := sc.Create(tmpRemote)
	if err != nil {
		return transferError(ctx, fmt.Errorf("failed to create remote file %s: %w", tmpRemote, err))
	}
	committed := false
	defer func() {
		_ = remoteFile.Close()
		if !committed {
			_ = sc.Remove(tmpRemote)
		}
	}()

	buf := make([]byte, 32*1024)
	var uploaded int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, err := localFile.Read(buf)
		if n > 0 {
			if _, werr := remoteFile.Write(buf[:n]); werr != nil {
				return transferError(ctx, werr)
			}
			uploaded += int64(n)
			if progress != nil {
				progress(uploaded, totalSize)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if err := remoteFile.Close(); err != nil {
		return fmt.Errorf("failed to flush remote file: %w", err)
	}
	// Metadata is best-effort; data integrity takes priority.
	if mode := stat.Mode().Perm(); mode != 0 {
		_ = sc.Chmod(tmpRemote, mode)
	}
	if mtime := stat.ModTime(); !mtime.IsZero() {
		_ = sc.Chtimes(tmpRemote, mtime, mtime)
	}
	if err := sc.Rename(tmpRemote, remotePath); err != nil {
		// Some servers refuse to replace an existing target on rename. Move
		// the existing target aside so it can be restored if the replacement
		// rename fails, instead of deleting it outright and losing the old file.
		bakRemote := fmt.Sprintf("%s.ctty-bak-%d-%d", remotePath, os.Getpid(), time.Now().UnixNano())
		if mvErr := sc.Rename(remotePath, bakRemote); mvErr != nil {
			return fmt.Errorf("failed to replace remote file %s: %w (move existing target aside: %v)", remotePath, err, mvErr)
		}
		if renameErr := sc.Rename(tmpRemote, remotePath); renameErr != nil {
			if restoreErr := sc.Rename(bakRemote, remotePath); restoreErr != nil {
				return fmt.Errorf("failed to replace remote file %s: %w (and could not restore backup %s: %v)", remotePath, renameErr, bakRemote, restoreErr)
			}
			return fmt.Errorf("failed to replace remote file %s: %w (original target preserved)", remotePath, renameErr)
		}
		// Only drop the backup once the replacement is in place.
		_ = sc.Remove(bakRemote)
	}
	committed = true
	return nil
}

// Upload uploads a local file to a remote path.
func (c *SFTPClient) Upload(localPath, remotePath string) error {
	return c.UploadWithProgress(localPath, remotePath, nil)
}

// Stat returns info about a remote path.
func (c *SFTPClient) Stat(path string) (os.FileInfo, error) {
	var info os.FileInfo
	err := c.withSession(func(sc *sftpWrapper) error {
		var err error
		info, err = sc.Stat(path)
		return err
	})
	return info, err
}

// Mkdir creates a directory on the remote host.
func (c *SFTPClient) Mkdir(path string) error {
	return c.withSession(func(sc *sftpWrapper) error {
		return sc.Mkdir(path)
	})
}

// Remove deletes a file on the remote host.
func (c *SFTPClient) Remove(path string) error {
	return c.withSession(func(sc *sftpWrapper) error {
		return sc.Remove(path)
	})
}

// RemoveAll deletes a remote file or directory recursively.
func (c *SFTPClient) RemoveAll(path string) error {
	return c.withSession(func(sc *sftpWrapper) error {
		return sc.RemoveAll(path)
	})
}

// Rename moves a remote file or directory to a new path.
func (c *SFTPClient) Rename(oldPath, newPath string) error {
	return c.withSession(func(sc *sftpWrapper) error {
		return sc.Rename(oldPath, newPath)
	})
}

// RealPath returns the canonical absolute path.
func (c *SFTPClient) RealPath(path string) (string, error) {
	var resolved string
	err := c.withSession(func(sc *sftpWrapper) error {
		var err error
		resolved, err = sc.RealPath(path)
		return err
	})
	return resolved, err
}

// formatLongEntry formats a remote entry similar to `ls -l` output.
func formatLongEntry(entry fs.DirEntry) string {
	info, err := entry.Info()
	if err != nil {
		return entry.Name()
	}
	mode := info.Mode().String()
	size := strconv.FormatInt(info.Size(), 10)
	modTime := info.ModTime().Format("Jan 02 15:04")
	prefix := " "
	if entry.IsDir() {
		prefix = "d"
	}
	return fmt.Sprintf("%s%-10s %8s %s %s", prefix, mode, size, modTime, entry.Name())
}

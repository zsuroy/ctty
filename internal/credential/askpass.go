package credential

import (
	"encoding/base64"
	"os"
	"strings"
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
	"CTTY_ASKPASS_TOKEN",
	"DISPLAY",
}

// AskpassEnv returns a copy of base suitable for a child ssh process. When a
// password is saved for hostName it installs ctty's built-in askpass settings;
// otherwise it returns a copy with stale askpass variables removed so a left-
// over CTTY_ASKPASS_TOKEN (e.g. in a reused shell) cannot authenticate as the
// wrong host. Any pre-existing values for the managed keys are dropped before
// ctty's are appended, so ctty's are the only ones the child can see.
func AskpassEnv(base []string, hostName string) []string {
	env := stripAskpassEnv(base)
	pass, ok := GetPassword(hostName)
	if !ok || pass == "" {
		return env
	}
	selfPath, err := os.Executable()
	if err != nil {
		return env
	}
	return append(env,
		"SSH_ASKPASS="+selfPath,
		"SSH_ASKPASS_REQUIRE=force",
		"CTTY_ASKPASS_TOKEN="+base64.StdEncoding.EncodeToString([]byte(pass)),
		"DISPLAY=ctty:0",
	)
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

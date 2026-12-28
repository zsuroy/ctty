package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/credential"
	"github.com/zsuroy/ctty/internal/peek"
)

var (
	execTags        string
	execHosts       string
	execConcurrency int
	execFormat      string
	execJSON        bool
	execListHosts   bool
	execDryRun      bool
	execTimeout     time.Duration
)

// execSSHCommand constructs the child ssh process. Injectable so tests can
// substitute a fake ssh without touching PATH (Windows cannot execute scripts
// via exec.Command directly).
var execSSHCommand = func(ctx context.Context, bounded bool, env []string, name string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if bounded {
		cmd = exec.CommandContext(ctx, name, args...)
	} else {
		cmd = exec.Command(name, args...)
	}
	cmd.Env = env
	return cmd
}

type execResult struct {
	Host     string `json:"host"`
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	Error    string `json:"error,omitempty"`
}

var execCmd = &cobra.Command{
	Use:   "exec [--tags tag1,tag2 | --hosts a,b] [--list-hosts] -- <command...>",
	Short: "Run a remote command on multiple SSH hosts",
	Long: `Execute a remote command on multiple hosts selected by tags and/or host names.

Selection (at least one required):
  --tags prod,web   hosts that have ANY of the listed tags
  --hosts a,b,c     explicit Host aliases

Preview without SSH:
  --list-hosts      print the exact Host aliases that would run (one per line;
                    --format json / --json prints a JSON string array). Exit 0 even when
                    the selection is empty. A remote command is optional and ignored.
  --dry-run         alias for --list-hosts

Default concurrency is 8 (--concurrency). Human-readable output by default;
--format json (or --json, case-insensitive) emits an array of
{host,ok,exit_code,stdout,stderr}.

Use --timeout (e.g. 10s) to bound each host's SSH command; a timed-out host
is reported as failed instead of blocking the whole batch forever.

Aggregate exit status is 0 if and only if every host succeeded.

Examples:
  ctty exec --tags prod --list-hosts
  ctty exec --tags prod -- uptime
  ctty exec --hosts web1,web2 -- df -h
  ctty exec --tags api --timeout 10s --format json -- systemctl is-active nginx
  ctty exec --tags api --json --list-hosts`,
	Args: cobra.ArbitraryArgs,
	Run:  runBatchExec,
}

func runBatchExec(cmd *cobra.Command, args []string) {
	listOnly := execListHosts || execDryRun

	remoteCmd := args
	if cmd.ArgsLenAtDash() >= 0 {
		remoteCmd = args[cmd.ArgsLenAtDash():]
	}
	if !listOnly && len(remoteCmd) == 0 {
		fmt.Fprintf(os.Stderr, "Error: remote command required (use -- before the command)\n")
		os.Exit(1)
	}

	tagList := parseTagsCSV(execTags)
	hostList := splitCSV(execHosts)
	if len(tagList) == 0 && len(hostList) == 0 {
		fmt.Fprintf(os.Stderr, "Error: specify --tags and/or --hosts\n")
		os.Exit(1)
	}

	hosts, err := loadSSHHosts()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading SSH config: %v\n", err)
		os.Exit(1)
	}

	selected := selectHosts(hosts, tagList, hostList)
	if listOnly {
		if err := printExecHostList(selected, execListFormat()); err != nil {
			fmt.Fprintf(os.Stderr, "Error marshaling JSON: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(selected) == 0 {
		fmt.Fprintf(os.Stderr, "Error: no hosts matched the selection\n")
		os.Exit(1)
	}

	if execConcurrency < 1 {
		execConcurrency = 8
	}

	results := runOnHosts(selected, remoteCmd, execConcurrency)

	allOK := true
	for _, r := range results {
		if !r.OK {
			allOK = false
			break
		}
	}

	if execWantsJSON() {
		b, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error marshaling JSON: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(string(b))
	} else {
		for _, r := range results {
			status := "OK"
			if !r.OK {
				status = fmt.Sprintf("FAIL (exit %d)", r.ExitCode)
				if r.Error != "" {
					status = fmt.Sprintf("FAIL (%s)", r.Error)
				}
			}
			fmt.Printf("=== %s: %s ===\n", r.Host, status)
			if r.Stdout != "" {
				fmt.Print(r.Stdout)
				if !strings.HasSuffix(r.Stdout, "\n") {
					fmt.Println()
				}
			}
			if r.Stderr != "" {
				fmt.Fprint(os.Stderr, r.Stderr)
				if !strings.HasSuffix(r.Stderr, "\n") {
					fmt.Fprintln(os.Stderr)
				}
			}
		}
	}

	if !allOK {
		os.Exit(1)
	}
}

func splitCSV(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func loadSSHHosts() ([]config.SSHHost, error) {
	if configFile != "" {
		return config.ParseSSHConfigFile(configFile)
	}
	return config.ParseSSHConfig()
}

// execWantsJSON reports whether exec output should be machine-readable JSON.
// --json is a shorthand for --format json, and --format is matched
// case-insensitively (with surrounding whitespace ignored) like the other
// agent-facing commands (backup, export, peek, ping, restore).
func execWantsJSON() bool {
	return normalizeOutputFormat(execFormat, execJSON) == "json"
}

func isExecJSONFormat(format string) bool {
	return wantsJSONOutput(format)
}

// execListFormat returns the format string understood by printExecHostList,
// folding the --json shorthand into "json".
func execListFormat() string {
	if execJSON {
		return "json"
	}
	return execFormat
}

// printExecHostList writes the selected Host aliases for --list-hosts.
// Human mode: one alias per line, no banners. JSON mode: a JSON string array.
// Empty selection prints nothing (or []) and is not an error.
func printExecHostList(hosts []config.SSHHost, format string) error {
	names := make([]string, 0, len(hosts))
	for _, h := range hosts {
		names = append(names, h.Name)
	}
	if isExecJSONFormat(format) {
		b, err := json.MarshalIndent(names, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	for _, name := range names {
		fmt.Println(name)
	}
	return nil
}

func selectHosts(hosts []config.SSHHost, tags, names []string) []config.SSHHost {
	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[n] = true
	}

	var selected []config.SSHHost
	seen := make(map[string]bool)

	// Tag selection applies only to visible hosts, matching ping --tags,
	// peek --tags, search, shell completion and the TUI. Explicit --hosts
	// still reaches hidden hosts (like ping --hosts), so hosts tagged
	// "hidden" stay connectable without being exposed by broad tag queries.
	visible := make(map[string]bool, len(hosts))
	for _, h := range config.FilterVisibleHosts(hosts) {
		visible[h.Name] = true
	}

	for _, h := range hosts {
		match := false
		if len(names) > 0 && nameSet[h.Name] {
			match = true
		}
		if len(tags) > 0 && visible[h.Name] && config.HostHasAnyTag(h.Tags, tags) {
			match = true
		}
		// If only tags were given, names empty — tag match is enough.
		// If only names — name match.
		// If both — OR semantics (either).
		if !match {
			continue
		}
		if seen[h.Name] {
			continue
		}
		seen[h.Name] = true
		selected = append(selected, h)
	}
	return selected
}

func runOnHosts(hosts []config.SSHHost, remoteCmd []string, concurrency int) []execResult {
	results := make([]execResult, len(hosts))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, h := range hosts {
		wg.Add(1)
		go func(i int, host config.SSHHost) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = runSSHCommandWithTimeout(host.Name, remoteCmd, execTimeout)
		}(i, h)
	}
	wg.Wait()
	return results
}

// runSSHCommand runs a remote command via the system ssh client (same path as
// ctty <host> <cmd>), capturing stdout/stderr instead of replacing the process.
func runSSHCommand(hostName string, remoteCmd []string) execResult {
	return runSSHCommandWithTimeout(hostName, remoteCmd, 0)
}

// runSSHCommandWithTimeout bounds both the TCP connect phase (ConnectTimeout)
// and the whole SSH command with a wall-clock context deadline. Without the
// latter, a host that accepts TCP but stalls during the handshake or a remote
// command that never returns blocks the entire batch indefinitely.
func runSSHCommandWithTimeout(hostName string, remoteCmd []string, timeout time.Duration) execResult {
	res := execResult{Host: hostName, ExitCode: 1}

	ctx := context.Background()
	bounded := timeout > 0
	if bounded {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	env := credential.AskpassEnv(os.Environ(), hostName, configFile, false)
	var args []string
	if configFile != "" {
		args = append(args, "-F", configFile)
	}
	if bounded {
		secs := int(timeout.Seconds())
		if secs < 1 {
			secs = 1
		}
		args = append(args, "-o", fmt.Sprintf("ConnectTimeout=%d", secs))
	}
	// When ctty installed an askpass helper for a saved password, OpenSSH's
	// BatchMode=yes (e.g. from ~/.ssh/config) would disable password auth
	// outright; share peek's helper so saved passwords work here too.
	args = append(args, peek.AskpassAuthOptions(env)...)
	args = append(args, "--", hostName)
	args = append(args, remoteCmd...)

	sshCmd := execSSHCommand(ctx, bounded, credential.AskpassCommandEnv(env, args), "ssh", args...)

	var stdout, stderr bytes.Buffer
	sshCmd.Stdout = &stdout
	sshCmd.Stderr = &stderr

	err := sshCmd.Run()
	res.Stdout = stdout.String()
	res.Stderr = stderr.String()

	if err == nil {
		res.OK = true
		res.ExitCode = 0
		return res
	}
	if ctx.Err() == context.DeadlineExceeded {
		res.Error = fmt.Sprintf("timed out after %s", timeout)
		return res
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok {
			res.ExitCode = status.ExitStatus()
		}
		return res
	}
	res.Error = err.Error()
	return res
}

func init() {
	RootCmd.AddCommand(execCmd)
	execCmd.Flags().StringVar(&execTags, "tags", "", "Comma-separated tags; hosts matching ANY tag are selected")
	execCmd.Flags().StringVar(&execHosts, "hosts", "", "Comma-separated Host aliases")
	execCmd.Flags().IntVar(&execConcurrency, "concurrency", 8, "Max parallel SSH sessions")
	execCmd.Flags().StringVar(&execFormat, "format", "", "Output format: json for machine-readable array")
	execCmd.Flags().BoolVar(&execJSON, "json", false, "Output in JSON format (shorthand for --format json)")
	execCmd.Flags().DurationVar(&execTimeout, "timeout", 0, "Per-host timeout for the SSH command (e.g. 10s); 0 disables")
	execCmd.Flags().BoolVar(&execListHosts, "list-hosts", false, "Print selected Host aliases without running SSH (empty selection exits 0)")
	execCmd.Flags().BoolVar(&execDryRun, "dry-run", false, "Alias for --list-hosts")
	registerExecCompletion(execCmd)
}

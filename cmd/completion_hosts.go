package cmd

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/zsuroy/ctty/internal/config"
)

// hostCompletionLoader loads the hosts offered for shell completion. It exists
// so tests can inject a fixed host list instead of reading the user's SSH
// config.
type hostCompletionLoader func() ([]config.SSHHost, error)

func realHostCompletionLoader() ([]config.SSHHost, error) {
	if configFile != "" {
		return config.ParseSSHConfigFile(configFile)
	}
	return config.ParseSSHConfig()
}

// completeHostNames offers host aliases for commands that accept one or more
// host positional arguments. Unlike RootCmd.ValidArgsFunction, which only
// completes the first argument, this works at every position and hides names
// already typed so a multi-host command never suggests the same host twice.
func completeHostNames(args []string, toComplete string, load hostCompletionLoader) ([]string, cobra.ShellCompDirective) {
	hosts, err := load()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	hosts = config.FilterVisibleHosts(hosts)

	used := make(map[string]bool, len(args))
	for _, arg := range args {
		used[strings.ToLower(arg)] = true
	}

	prefix := strings.ToLower(toComplete)
	var completions []string
	for _, host := range hosts {
		nameLower := strings.ToLower(host.Name)
		if used[nameLower] || !strings.HasPrefix(nameLower, prefix) {
			continue
		}
		completions = append(completions, host.Name)
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// completeSingleHostName offers host aliases for commands whose only host
// positional is the first argument (the root connect command and `info`). It
// keeps the first-argument-only rule those commands already had, but reuses
// completeHostNames so hidden hosts are filtered out consistently everywhere
// and the loader logic lives in one place.
func completeSingleHostName(args []string, toComplete string, load hostCompletionLoader) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeHostNames(nil, toComplete, load)
}

// completeHostTags completes a --tags value, which is a comma-separated list.
// Only the segment after the last comma is completed; earlier tags are kept as
// a prefix so the returned word can replace the one under the cursor.
func completeHostTags(toComplete string, load hostCompletionLoader) ([]string, cobra.ShellCompDirective) {
	hosts, err := load()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	hosts = config.FilterVisibleHosts(hosts)

	prefix := ""
	segment := toComplete
	if i := strings.LastIndex(toComplete, ","); i >= 0 {
		prefix = toComplete[:i+1]
		segment = toComplete[i+1:]
	}

	lower := strings.ToLower(segment)
	seen := make(map[string]bool)
	var completions []string
	for _, host := range hosts {
		for _, tag := range host.Tags {
			tagLower := strings.ToLower(tag)
			if seen[tagLower] || !strings.HasPrefix(tagLower, lower) {
				continue
			}
			seen[tagLower] = true
			completions = append(completions, prefix+tag)
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// completeCSVHostNames completes a comma-separated --hosts value: only the
// segment after the last comma is offered, hidden hosts stay out and aliases
// already listed (case-insensitively) are not suggested again.
func completeCSVHostNames(toComplete string, load hostCompletionLoader) ([]string, cobra.ShellCompDirective) {
	hosts, err := load()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	hosts = config.FilterVisibleHosts(hosts)

	prefix := ""
	segment := toComplete
	if i := strings.LastIndex(toComplete, ","); i >= 0 {
		prefix = toComplete[:i+1]
		segment = toComplete[i+1:]
	}

	// Only earlier segments are already selected; the final segment is the
	// prefix under the cursor and must not exclude its own matches.
	used := make(map[string]bool)
	if i := strings.LastIndex(toComplete, ","); i >= 0 {
		for _, part := range strings.Split(toComplete[:i], ",") {
			used[strings.ToLower(strings.TrimSpace(part))] = true
		}
	}

	lower := strings.ToLower(segment)
	var completions []string
	for _, host := range hosts {
		nameLower := strings.ToLower(host.Name)
		if used[nameLower] || !strings.HasPrefix(nameLower, lower) {
			continue
		}
		completions = append(completions, prefix+host.Name)
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// registerMultiHostCompletion wires shell completion for commands that take a
// list of hosts (currently ping and peek): host aliases at every positional
// slot, plus enum values for --format and tag values for --tags.
func registerMultiHostCompletion(cmd *cobra.Command) {
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeHostNames(args, toComplete, realHostCompletionLoader)
	}
	// RegisterFlagCompletionFunc requires the flags to exist, so callers must
	// invoke this after declaring their flags.
	registerFormatCompletion(cmd, "table", "json")
	_ = cmd.RegisterFlagCompletionFunc("tags", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeHostTags(toComplete, realHostCompletionLoader)
	})
}

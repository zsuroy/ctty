package cmd

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/zsuroy/ctty/internal/config"
)

// completeSearchQuery completes the single [query] argument of `ctty search`.
// Search matches both host names and tags, so both are offered: host names as
// typed, and tags once the user starts typing one. A leading '#' switches tag
// completion on explicitly ("#web" -> "#webserver"), while a bare word offers
// tags without the marker since search accepts both spellings. --tags and
// --names narrow the candidates to the field they restrict the search to.
func completeSearchQuery(args []string, toComplete string, tagsOnly, namesOnly bool, load hostCompletionLoader) ([]string, cobra.ShellCompDirective) {
	// search takes at most one query argument.
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	hosts, err := load()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	hosts = config.FilterVisibleHosts(hosts)

	lower := strings.ToLower(toComplete)
	tagMarked := strings.HasPrefix(toComplete, "#")

	seen := make(map[string]bool)
	var completions []string
	add := func(value string) {
		key := strings.ToLower(value)
		if seen[key] || !strings.HasPrefix(key, lower) {
			return
		}
		seen[key] = true
		completions = append(completions, value)
	}

	if !tagsOnly {
		for _, host := range hosts {
			add(host.Name)
		}
	}
	if !namesOnly {
		for _, host := range hosts {
			for _, tag := range host.Tags {
				if tagMarked {
					add("#" + tag)
				} else {
					add(tag)
				}
			}
		}
	}

	return completions, cobra.ShellCompDirectiveNoFileComp
}

// registerSearchCompletion wires shell completion for `ctty search`: the
// --format enum and the query argument (host names and tags). Callers must
// invoke this after declaring the flags.
func registerSearchCompletion(cmd *cobra.Command) {
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeSearchQuery(args, toComplete, tagsOnly, namesOnly, realHostCompletionLoader)
	}
	registerFormatCompletion(cmd, "table", "json", "simple")
}

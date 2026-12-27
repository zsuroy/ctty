package cmd

import (
	"github.com/spf13/cobra"
)

// registerHostCLICompletion wires shell completion for the flags shared by
// `ctty add` and `ctty edit`:
//   - --proxy-jump completes existing host aliases (a bastion is almost always
//     another saved host), with hidden hosts excluded.
//   - --tags completes one comma-separated tag at a time from the hosts in the
//     config (same behaviour as the multi-host/search commands).
//   - --format completes the only documented value, "json".
//
// When completePositional is true (edit), the single positional <hostname> also
// completes from existing hosts. `add`'s positional is the alias for a NEW host,
// so it is deliberately left to the default file completion.
//
// Callers must invoke this after registerHostCLIFlags has declared the flags.
func registerHostCLICompletion(cmd *cobra.Command, completePositional bool) {
	_ = cmd.RegisterFlagCompletionFunc("proxy-jump", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeHostNames(nil, toComplete, realHostCompletionLoader)
	})
	_ = cmd.RegisterFlagCompletionFunc("tags", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeHostTags(toComplete, realHostCompletionLoader)
	})
	registerJSONFormatCompletion(cmd)
	if completePositional {
		cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			// edit takes exactly one host argument.
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return completeHostNames(nil, toComplete, realHostCompletionLoader)
		}
	}
}

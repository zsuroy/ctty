package cmd

import "github.com/spf13/cobra"

// registerExecCompletion wires Tab completion for ctty exec's selection and
// output flags. Call after the flags have been declared on the command.
func registerExecCompletion(cmd *cobra.Command) {
	registerJSONFormatCompletion(cmd)
	_ = cmd.RegisterFlagCompletionFunc("tags", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeHostTags(toComplete, realHostCompletionLoader)
	})
	_ = cmd.RegisterFlagCompletionFunc("hosts", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeCSVHostNames(toComplete, realHostCompletionLoader)
	})
}

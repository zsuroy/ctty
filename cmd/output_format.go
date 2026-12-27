package cmd

import (
	"strings"

	"github.com/spf13/cobra"
)

// normalizeOutputFormat resolves a command's --format value together with its
// --json shorthand into a canonical lowercase format string. All agent-facing
// commands accept --format JSON (case-insensitive, whitespace ignored) and the
// --json shorthand, matching exec/backup/restore/peek/ping.
func normalizeOutputFormat(format string, jsonShorthand bool) string {
	if jsonShorthand {
		return "json"
	}
	return strings.ToLower(strings.TrimSpace(format))
}

// wantsJSONOutput reports whether the given --format value requests JSON.
func wantsJSONOutput(format string) bool {
	return normalizeOutputFormat(format, false) == "json"
}

// registerFormatCompletion wires --format value completion. Must be called
// after the flag has been declared on the command.
func registerFormatCompletion(cmd *cobra.Command, values ...string) {
	_ = cmd.RegisterFlagCompletionFunc("format", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return filterQuickPrefix(values, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}

// registerJSONFormatCompletion wires --format completion for commands whose
// only machine-readable output format is json.
func registerJSONFormatCompletion(cmd *cobra.Command) {
	registerFormatCompletion(cmd, "json")
}

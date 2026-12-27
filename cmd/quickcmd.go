package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zsuroy/ctty/internal/serialconfig"
	"github.com/zsuroy/ctty/internal/telnetconfig"
)

// quickcmd exposes the serial and telnet assistant quick-command bars to
// agents and scripts. Until now the only editor was the in-app F9 form, so a
// non-interactive caller could not provision the eight slots at all.
//
// The command speaks the same on-disk JSON the TUI reads, so edits here show
// up in the assistant on its next launch and vice versa.

var (
	quickListFormat string
	quickJSON       bool
	quickAddHex     bool
	quickAddAt      int
	quickSetLabel   string
	quickSetValue   string
	quickSetHex     string // "" = unchanged, "true"/"false" otherwise
)

// quickCmdSlot is the protocol-neutral wire shape for list/export. Both
// config packages store the same three fields; printing one schema keeps
// agents from having to special-case serial vs telnet.
type quickCmdSlot struct {
	Index int    `json:"index"`
	Label string `json:"label"`
	Value string `json:"value"`
	Hex   bool   `json:"hex"`
}

type quickCmdList struct {
	Protocol string         `json:"protocol"`
	Slots    []quickCmdSlot `json:"slots"`
}

// quickStore is the small surface the command needs from either protocol.
// Keeping it behind functions makes the command logic unit-testable without
// touching the real config directory.
type quickStore struct {
	name string
	load func() ([]quickCmdSlot, error)
	save func([]quickCmdSlot) error
}

func serialQuickStore() quickStore {
	return quickStore{
		name: "serial",
		load: func() ([]quickCmdSlot, error) {
			cmds, err := serialconfig.LoadQuickCmds()
			if err != nil {
				return nil, err
			}
			out := make([]quickCmdSlot, len(cmds))
			for i, c := range cmds {
				out[i] = quickCmdSlot{Index: i, Label: c.Label, Value: c.Value, Hex: c.Hex}
			}
			return out, nil
		},
		save: func(slots []quickCmdSlot) error {
			cmds := make([]serialconfig.QuickCmd, len(slots))
			for i, s := range slots {
				cmds[i] = serialconfig.QuickCmd{Label: s.Label, Value: s.Value, Hex: s.Hex}
			}
			return serialconfig.SaveQuickCmds(cmds)
		},
	}
}

func telnetQuickStore() quickStore {
	return quickStore{
		name: "telnet",
		load: func() ([]quickCmdSlot, error) {
			cmds, err := telnetconfig.LoadTelnetQuickCmds()
			if err != nil {
				return nil, err
			}
			out := make([]quickCmdSlot, len(cmds))
			for i, c := range cmds {
				out[i] = quickCmdSlot{Index: i, Label: c.Label, Value: c.Value, Hex: c.Hex}
			}
			return out, nil
		},
		save: func(slots []quickCmdSlot) error {
			cmds := make([]telnetconfig.TelnetQuickCmd, len(slots))
			for i, s := range slots {
				cmds[i] = telnetconfig.TelnetQuickCmd{Label: s.Label, Value: s.Value, Hex: s.Hex}
			}
			return telnetconfig.SaveTelnetQuickCmds(cmds)
		},
	}
}

func storeFor(protocol string) (quickStore, error) {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "serial":
		return serialQuickStore(), nil
	case "telnet":
		return telnetQuickStore(), nil
	}
	return quickStore{}, fmt.Errorf("unknown protocol %q (want serial or telnet)", protocol)
}

// renumberSlots keeps Index in sync with a slot's position. Index is part
// of the exported JSON and is printed as the 1-based slot number, so an
// insert or removal must renumber every following slot: otherwise a slot
// added at position 1 and the old first slot both print as "1", and export
// emits duplicate/gapped indices.
func renumberSlots(slots []quickCmdSlot) {
	for i := range slots {
		slots[i].Index = i
	}
}

// parseSlotIndex accepts the 1-based slot numbers the UI shows (Alt+1..8)
// and returns a 0-based slice index.
func parseSlotIndex(arg string, count int) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(arg), "#"))
	if err != nil || n < 1 || n > count {
		return 0, fmt.Errorf("slot must be between 1 and %d, got %q", count, arg)
	}
	return n - 1, nil
}

// validateQuickCmdPayload checks a slot's hex payload with the very same
// decoder the TUI uses to flag a bad entry live (QuickCmd/TelnetQuickCmd
// .ByteCount() < 0). ASCII slots always pass. The CLI used to write any string
// into a hex slot, so `quickcmd add --hex BAD` or `set --hex-mode=true` could
// persist a frame that only failed later, at send time, with no hint as to
// which slot was broken. Validation here keeps the file trustworthy.
func validateQuickCmdPayload(protocol string, slot quickCmdSlot) error {
	if !slot.Hex {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "serial":
		_, err := (serialconfig.QuickCmd{Label: slot.Label, Value: slot.Value, Hex: slot.Hex}).Payload()
		return err
	case "telnet":
		_, err := (telnetconfig.TelnetQuickCmd{Label: slot.Label, Value: slot.Value, Hex: slot.Hex}).Payload()
		return err
	}
	return nil
}

func quickListOutputFormat() string {
	return normalizeOutputFormat(quickListFormat, quickJSON)
}

func printQuickList(store quickStore, slots []quickCmdSlot, format string) {
	list := quickCmdList{Protocol: store.name, Slots: slots}
	if format == "json" {
		_ = json.NewEncoder(os.Stdout).Encode(list)
		return
	}
	fmt.Printf("%s quick commands:\n", store.name)
	for _, s := range slots {
		kind := "ascii"
		if s.Hex {
			kind = "hex"
		}
		fmt.Printf("  %d. %-16s [%s] %s\n", s.Index+1, s.Label, kind, s.Value)
	}
}

var quickcmdCmd = &cobra.Command{
	Use:   "quickcmd <serial|telnet> <list|add|set|rm|import|export>",
	Short: "Manage serial/telnet assistant quick commands non-interactively",
	Long: `Manage the quick-command bar of the serial or telnet assistant without
opening the TUI. Slots are numbered 1..N the same way as the Alt+1..8 keys.

Forms:
  ctty quickcmd serial list [--format json]        List all slots
  ctty quickcmd telnet list [--format json]
  ctty quickcmd serial add <label> <value> [--hex] [--at N]
                                                    Add a slot (default: append)
  ctty quickcmd serial set <slot> [--label X] [--value Y] [--hex-mode=true|false]
                                                    Edit an existing slot
  ctty quickcmd serial rm <slot>                    Remove a slot
  ctty quickcmd serial export                       Print the raw slot JSON
  ctty quickcmd serial import <file.json>           Replace all slots from JSON

The TUI reads the same files, so changes appear in the assistant on its next
launch. --format json gives a stable schema for scripts. Hex values are checked
before saving with the same decoder the assistant uses, so a malformed frame is
rejected here instead of failing silently when the slot is sent.

Tab completion covers the protocol, the action, the live slot numbers for
set/rm (with their labels) and the enum flag values.`,
	Args: cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := storeFor(args[0])
		if err != nil {
			return err
		}
		return runQuickCmd(store, args[1], args[2:])
	},
}

// runQuickCmdImport replaces every slot from a JSON file. It deliberately
// never reads the current on-disk slots: import is the recovery path for a
// corrupt quick-command file, so a load failure there must not abort it.
func runQuickCmdImport(store quickStore, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("import requires <file.json>")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return fmt.Errorf("reading import file: %w", err)
	}
	var incoming []quickCmdSlot
	if err := json.Unmarshal(data, &incoming); err != nil {
		return fmt.Errorf("parsing import file: %w", err)
	}
	if len(incoming) == 0 {
		return fmt.Errorf("import file contains no slots")
	}
	clean := make([]quickCmdSlot, len(incoming))
	for i, s := range incoming {
		if strings.TrimSpace(s.Label) == "" {
			return fmt.Errorf("slot %d has an empty label", i+1)
		}
		clean[i] = quickCmdSlot{Index: i, Label: s.Label, Value: s.Value, Hex: s.Hex}
		if err := validateQuickCmdPayload(store.name, clean[i]); err != nil {
			return fmt.Errorf("slot %d (%q): %w", i+1, s.Label, err)
		}
	}
	if err := store.save(clean); err != nil {
		return fmt.Errorf("saving quick commands: %w", err)
	}
	printQuickList(store, clean, quickListOutputFormat())
	return nil
}

func runQuickCmd(store quickStore, action string, args []string) error {
	// `import` overwrites the whole store and never needs the current slots.
	// Handle it before loading so a corrupt config file can be repaired by
	// importing a known-good one — the main reason to reach for import.
	if action == "import" {
		return runQuickCmdImport(store, args)
	}

	slots, err := store.load()
	if err != nil {
		return fmt.Errorf("loading quick commands: %w", err)
	}
	// List/export/set must report the real slot numbers even if a store
	// hands back stale Index fields.
	renumberSlots(slots)

	switch action {
	case "list":
		if len(args) != 0 {
			return fmt.Errorf("list takes no arguments")
		}
		printQuickList(store, slots, quickListOutputFormat())
		return nil

	case "export":
		if len(args) != 0 {
			return fmt.Errorf("export takes no arguments")
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(slots)

	case "add":
		if len(args) != 2 {
			return fmt.Errorf("add requires <label> <value>")
		}
		slot := quickCmdSlot{Label: args[0], Value: args[1], Hex: quickAddHex}
		if strings.TrimSpace(slot.Label) == "" {
			return fmt.Errorf("label must not be empty")
		}
		if err := validateQuickCmdPayload(store.name, slot); err != nil {
			return fmt.Errorf("cannot add slot %q: %w", slot.Label, err)
		}
		at := len(slots) + 1
		if quickAddAt > 0 {
			at = quickAddAt
		}
		idx, err := parseSlotIndex(strconv.Itoa(at), len(slots)+1)
		if err != nil {
			return err
		}
		slot.Index = idx
		slots = append(slots, quickCmdSlot{})
		copy(slots[idx+1:], slots[idx:])
		slots[idx] = slot
		renumberSlots(slots)
		if err := store.save(slots); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, slots, quickListOutputFormat())
		return nil

	case "set":
		if len(args) != 1 {
			return fmt.Errorf("set requires <slot>")
		}
		idx, err := parseSlotIndex(args[0], len(slots))
		if err != nil {
			return err
		}
		if quickSetLabel == "" && quickSetValue == "" && quickSetHex == "" {
			return fmt.Errorf("set requires at least one of --label, --value or --hex")
		}
		if quickSetLabel != "" {
			slots[idx].Label = quickSetLabel
		}
		if quickSetValue != "" {
			slots[idx].Value = quickSetValue
		}
		if quickSetHex != "" {
			b, err := strconv.ParseBool(quickSetHex)
			if err != nil {
				return fmt.Errorf("--hex must be true or false, got %q", quickSetHex)
			}
			slots[idx].Hex = b
		}
		// Validate the final slot, not just the new value: flipping an ASCII
		// slot to hex with --hex-mode=true alone must also be checked.
		if err := validateQuickCmdPayload(store.name, slots[idx]); err != nil {
			return fmt.Errorf("slot %s: %w", args[0], err)
		}
		if err := store.save(slots); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, slots, quickListOutputFormat())
		return nil

	case "rm":
		if len(args) != 1 {
			return fmt.Errorf("rm requires <slot>")
		}
		idx, err := parseSlotIndex(args[0], len(slots))
		if err != nil {
			return err
		}
		slots = append(slots[:idx], slots[idx+1:]...)
		renumberSlots(slots)
		if err := store.save(slots); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, slots, quickListOutputFormat())
		return nil

	}

	return fmt.Errorf("unknown action %q (want list|add|set|rm|import|export)", action)
}

// Shell completion. Every other protocol command (ftp/sftp/webdav/s3/serial/
// telnet) teaches the shell its arguments, but quickcmd shipped without it:
// agents and humans alike had to know the protocol/action vocabulary and count
// slots by hand. Completing the two vocabularies and the live slot numbers
// makes the command discoverable and keeps slot indices honest.
var (
	quickcmdProtocols = []string{"serial", "telnet"}
	quickcmdActions   = []string{"list", "add", "set", "rm", "import", "export"}
)

// quickCmdSlotLoader is the seam between the real on-disk store and tests:
// completion reads the live slots so set/rm can offer the numbers the user
// actually has, while tests inject an in-memory store.
type quickCmdSlotLoader func(protocol string) ([]quickCmdSlot, error)

func realQuickCmdSlotLoader(protocol string) ([]quickCmdSlot, error) {
	store, err := storeFor(protocol)
	if err != nil {
		return nil, err
	}
	return store.load()
}

func filterQuickPrefix(items []string, toComplete string) []string {
	lower := strings.ToLower(toComplete)
	var out []string
	for _, it := range items {
		if strings.HasPrefix(strings.ToLower(it), lower) {
			out = append(out, it)
		}
	}
	return out
}

// quickcmdCompletionFor completes `ctty quickcmd <protocol> <action> [slot]`.
// Slot candidates carry the label after a tab so shells show "1  AT" while
// inserting just "1" — the number the command expects.
func quickcmdCompletionFor(args []string, toComplete string, load quickCmdSlotLoader) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return filterQuickPrefix(quickcmdProtocols, toComplete), cobra.ShellCompDirectiveNoFileComp
	case 1:
		return filterQuickPrefix(quickcmdActions, toComplete), cobra.ShellCompDirectiveNoFileComp
	case 2:
		switch args[1] {
		case "set", "rm":
			slots, err := load(args[0])
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			var out []string
			for i, slot := range slots {
				candidate := strconv.Itoa(i + 1)
				if slot.Label != "" {
					candidate += "\t" + slot.Label
				}
				out = append(out, candidate)
			}
			return filterQuickPrefix(out, toComplete), cobra.ShellCompDirectiveNoFileComp
		case "import":
			// import takes a JSON file — let the shell complete paths.
			return nil, cobra.ShellCompDirectiveDefault
		}
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

func init() {
	RootCmd.AddCommand(quickcmdCmd)
	quickcmdCmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return quickcmdCompletionFor(args, toComplete, realQuickCmdSlotLoader)
	}
	quickcmdCmd.Flags().StringVar(&quickListFormat, "format", "", "Output format: json (for list)")
	quickcmdCmd.Flags().BoolVar(&quickJSON, "json", false, "Output in JSON format (shorthand for --format json)")
	quickcmdCmd.Flags().BoolVar(&quickAddHex, "hex", false, "Treat the added value as hex bytes")
	quickcmdCmd.Flags().IntVar(&quickAddAt, "at", 0, "Insert the new slot at this 1-based position (default: append)")
	quickcmdCmd.Flags().StringVar(&quickSetLabel, "label", "", "New label for set")
	quickcmdCmd.Flags().StringVar(&quickSetValue, "value", "", "New value for set")
	quickcmdCmd.Flags().StringVar(&quickSetHex, "hex-mode", "", "New hex flag for set: true or false")
	// RegisterFlagCompletionFunc needs the flag to exist first, so these come
	// after the flag declarations above.
	registerJSONFormatCompletion(quickcmdCmd)
	_ = quickcmdCmd.RegisterFlagCompletionFunc("hex-mode", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return filterQuickPrefix([]string{"true", "false"}, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}

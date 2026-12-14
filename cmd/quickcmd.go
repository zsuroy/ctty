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

// parseSlotIndex accepts the 1-based slot numbers the UI shows (Alt+1..8)
// and returns a 0-based slice index.
func parseSlotIndex(arg string, count int) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(arg), "#"))
	if err != nil || n < 1 || n > count {
		return 0, fmt.Errorf("slot must be between 1 and %d, got %q", count, arg)
	}
	return n - 1, nil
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
launch. --format json gives a stable schema for scripts.`,
	Args: cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := storeFor(args[0])
		if err != nil {
			return err
		}
		return runQuickCmd(store, args[1], args[2:])
	},
}

func runQuickCmd(store quickStore, action string, args []string) error {
	slots, err := store.load()
	if err != nil {
		return fmt.Errorf("loading quick commands: %w", err)
	}

	switch action {
	case "list":
		if len(args) != 0 {
			return fmt.Errorf("list takes no arguments")
		}
		printQuickList(store, slots, quickListFormat)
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
		if err := store.save(slots); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, slots, quickListFormat)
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
		if err := store.save(slots); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, slots, quickListFormat)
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
		if err := store.save(slots); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, slots, quickListFormat)
		return nil

	case "import":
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
		}
		if err := store.save(clean); err != nil {
			return fmt.Errorf("saving quick commands: %w", err)
		}
		printQuickList(store, clean, quickListFormat)
		return nil
	}

	return fmt.Errorf("unknown action %q (want list|add|set|rm|import|export)", action)
}

func init() {
	RootCmd.AddCommand(quickcmdCmd)
	quickcmdCmd.Flags().StringVar(&quickListFormat, "format", "", "Output format: json (for list)")
	quickcmdCmd.Flags().BoolVar(&quickAddHex, "hex", false, "Treat the added value as hex bytes")
	quickcmdCmd.Flags().IntVar(&quickAddAt, "at", 0, "Insert the new slot at this 1-based position (default: append)")
	quickcmdCmd.Flags().StringVar(&quickSetLabel, "label", "", "New label for set")
	quickcmdCmd.Flags().StringVar(&quickSetValue, "value", "", "New value for set")
	quickcmdCmd.Flags().StringVar(&quickSetHex, "hex-mode", "", "New hex flag for set: true or false")
}

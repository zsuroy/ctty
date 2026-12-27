package ui

import (
	"errors"
	"fmt"

	"github.com/zsuroy/ctty/internal/config"
)

// App-config seams for preference persistence. Tests use them to inject a
// failed load or save without relying on OS-specific permissions.
var (
	loadAppConfig = config.LoadAppConfig
	saveAppConfig = config.SaveAppConfig
)

// persistLayoutPreference updates a single field in config.json while keeping
// every other preference intact.
//
// A failed LoadAppConfig MUST NOT be replaced by defaults and written out:
// that would permanently wipe the user's language, theme, key bindings, sort
// mode, start modes and other layouts just because a layout toggle happened
// while config.json was transiently unreadable (or corrupt with its recovery
// backup failing). Startup (NewModel) already warns and uses in-memory defaults
// in that situation without overwriting the file; preference saves must do the
// same. Both the load and save errors are returned so callers can tell the user
// the change was not persisted.
func persistLayoutPreference(apply func(*config.AppConfig)) error {
	cfg, err := loadAppConfig()
	if err != nil {
		return fmt.Errorf("load app config: %w", err)
	}
	if cfg == nil {
		return errors.New("load app config: nil config")
	}
	apply(cfg)
	return saveAppConfig(cfg)
}

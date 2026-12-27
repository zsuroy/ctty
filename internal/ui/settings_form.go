package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/zsuroy/ctty/internal/config"
	"github.com/zsuroy/ctty/internal/i18n"
	"github.com/zsuroy/ctty/internal/ui/theme"
)

type settingsCloseMsg struct {
	Saved     bool
	AppConfig *config.AppConfig
}

type settingsFormModel struct {
	styles    Styles
	width     int
	height    int
	appConfig config.AppConfig
	form      *huh.Form
	viewport  viewport.Model
	err       string

	langVal         string
	themeVal        string
	updateVal       bool
	disableEscVal   bool
	quietVal        bool
	ftpLayoutVal    string
	sftpLayoutVal   string
	webdavLayoutVal string
	s3LayoutVal     string
	serialModeVal   string
	telnetModeVal   string
	confirmSave     bool

	prevTheme string
	// Language changes are previewed immediately; remember what was active
	// when the form opened so cancelling can put it back.
	originalLang string
	previewLang  string
	saved        bool
	cancelled    bool
}

// NewSettingsForm creates a new modern settings form based on charmbracelet/huh
func NewSettingsForm(styles Styles, width, height int, appConfig *config.AppConfig) *settingsFormModel {
	cfg := config.GetDefaultAppConfig()
	if appConfig != nil {
		cfg = *appConfig
	}

	langVal := cfg.Language
	if langVal == "" {
		langVal = "auto"
	}

	themeVal := cfg.Theme
	if themeVal == "" {
		themeVal = "default"
	}

	updateVal := cfg.IsUpdateCheckEnabled()
	disableEscVal := cfg.KeyBindings.DisableEscQuit
	quietVal := cfg.Quiet

	ftpLayoutVal := string(config.NormalizeFTPLayout(cfg.FTPLayout))
	sftpLayoutVal := string(config.NormalizeSFTPLayout(cfg.SFTPLayout))
	webdavLayoutVal := string(config.NormalizeWebDAVLayout(cfg.WebDAVLayout))
	s3LayoutVal := string(config.NormalizeS3Layout(cfg.S3Layout))
	serialModeVal := config.NormalizeSerialStartMode(cfg.SerialStartMode)
	telnetModeVal := config.NormalizeTelnetStartMode(cfg.TelnetStartMode)

	m := &settingsFormModel{
		styles:          styles,
		width:           width,
		height:          height,
		appConfig:       cfg,
		langVal:         langVal,
		themeVal:        themeVal,
		updateVal:       updateVal,
		disableEscVal:   disableEscVal,
		quietVal:        quietVal,
		ftpLayoutVal:    ftpLayoutVal,
		sftpLayoutVal:   sftpLayoutVal,
		webdavLayoutVal: webdavLayoutVal,
		s3LayoutVal:     s3LayoutVal,
		serialModeVal:   serialModeVal,
		telnetModeVal:   telnetModeVal,
		confirmSave:     true,
		prevTheme:       themeVal,
		originalLang:    i18n.CurrentLang(),
		previewLang:     langVal,
	}

	m.buildForm()
	return m
}

func (m *settingsFormModel) buildForm() {
	allThemes := theme.AllThemes()
	themeOptions := make([]huh.Option[string], len(allThemes))
	for i, t := range allThemes {
		themeOptions[i] = huh.NewOption(t.Name, t.ID)
	}

	currentHuhTheme := theme.GetTheme(m.themeVal).HuhTheme()
	innerW := formPageInnerWidth(m.width)
	if innerW < 20 {
		innerW = 20
	}

	m.form = huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Key("lang").
				Title(i18n.T("settings.lang_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("settings.lang_auto"), "auto"),
					huh.NewOption(i18n.T("settings.lang_zh"), "zh_CN"),
					huh.NewOption(i18n.T("settings.lang_en"), "en"),
				).
				Value(&m.langVal),

			huh.NewSelect[string]().
				Key("theme").
				Title(i18n.T("settings.theme_label")).
				Inline(true).
				Options(themeOptions...).
				Value(&m.themeVal),

			huh.NewSelect[bool]().
				Key("update").
				Title(i18n.T("settings.update_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("settings.update_on"), true),
					huh.NewOption(i18n.T("settings.update_off"), false),
				).
				Value(&m.updateVal),

			huh.NewSelect[bool]().
				Key("esc").
				Title(i18n.T("settings.esc_quit_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("settings.esc_on"), false),
					huh.NewOption(i18n.T("settings.esc_off"), true),
				).
				Value(&m.disableEscVal),

			huh.NewSelect[bool]().
				Key("quiet").
				Title(i18n.T("settings.quiet_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("settings.quiet_off"), false),
					huh.NewOption(i18n.T("settings.quiet_on"), true),
				).
				Value(&m.quietVal),

			huh.NewSelect[string]().
				Key("ftp").
				Title(i18n.T("settings.ftp_layout_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("ftp.layout_dual"), "dual"),
					huh.NewOption(i18n.T("ftp.layout_single"), "single"),
				).
				Value(&m.ftpLayoutVal),

			huh.NewSelect[string]().
				Key("sftp").
				Title(i18n.T("settings.sftp_layout_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("sftp.layout_dual"), "dual"),
					huh.NewOption(i18n.T("sftp.layout_single"), "single"),
				).
				Value(&m.sftpLayoutVal),

			huh.NewSelect[string]().
				Key("webdav").
				Title(i18n.T("settings.webdav_layout_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("webdav.layout_dual"), "dual"),
					huh.NewOption(i18n.T("webdav.layout_single"), "single"),
				).
				Value(&m.webdavLayoutVal),

			huh.NewSelect[string]().
				Key("s3").
				Title(i18n.T("settings.s3_layout_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("s3.layout_dual"), "dual"),
					huh.NewOption(i18n.T("s3.layout_single"), "single"),
				).
				Value(&m.s3LayoutVal),

			huh.NewSelect[string]().
				Key("serial_mode").
				Title(i18n.T("settings.serial_mode_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("settings.serial_mode_auto"), config.SerialStartAuto),
					huh.NewOption(i18n.T("settings.serial_mode_assistant"), config.SerialStartAssistant),
					huh.NewOption(i18n.T("settings.serial_mode_raw"), config.SerialStartRaw),
				).
				Value(&m.serialModeVal),

			huh.NewSelect[string]().
				Key("telnet_mode").
				Title(i18n.T("settings.telnet_mode_label")).
				Inline(true).
				Options(
					huh.NewOption(i18n.T("settings.telnet_mode_auto"), config.TelnetStartAuto),
					huh.NewOption(i18n.T("settings.telnet_mode_assistant"), config.TelnetStartAssistant),
					huh.NewOption(i18n.T("settings.telnet_mode_raw"), config.TelnetStartRaw),
				).
				Value(&m.telnetModeVal),

			huh.NewConfirm().
				Key("save").
				Title(i18n.T("settings.save_prompt")).
				Affirmative(i18n.T("settings.save_confirm")).
				Negative(i18n.T("settings.cancel")).
				Value(&m.confirmSave),
		),
	).WithLayout(huh.LayoutStack).
		WithTheme(currentHuhTheme).
		WithWidth(innerW).
		WithShowHelp(false)
}

// applyLanguagePreview switches the whole form to the language the user just
// selected. All field values live on the model, so rebuilding only refreshes
// the translated labels; the focused field is restored by key.
func (m *settingsFormModel) applyLanguagePreview() {
	focusedKey := ""
	if m.form != nil {
		if focused := m.form.GetFocusedField(); focused != nil {
			focusedKey = focused.GetKey()
		}
	}

	i18n.Init(m.langVal)
	m.previewLang = m.langVal
	m.buildForm()

	if m.form == nil || focusedKey == "" {
		return
	}
	for i := 0; i < 32; i++ {
		focused := m.form.GetFocusedField()
		if focused == nil || focused.GetKey() == focusedKey {
			return
		}
		m.form.NextField()
	}
}

// restoreLanguagePreview puts back the language that was active when the form
// opened, so Escape never leaves the rest of the app in a previewed language.
func (m *settingsFormModel) restoreLanguagePreview() {
	if m.previewLang != m.originalLang || i18n.CurrentLang() != m.originalLang {
		i18n.SetLang(m.originalLang)
		m.previewLang = m.originalLang
	}
}

func (m *settingsFormModel) Init() tea.Cmd {
	if m.form != nil {
		return m.form.Init()
	}
	return nil
}

func (m *settingsFormModel) Update(msg tea.Msg) (*settingsFormModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		innerW := formPageInnerWidth(m.width)
		if innerW < 20 {
			innerW = 20
		}
		if m.form != nil {
			m.form.WithWidth(innerW)
		}
		return m, nil

	case tea.KeyMsg:
		switch {
		case msg.String() == "esc" || msg.String() == "ctrl+c":
			m.cancelled = true
			m.restoreLanguagePreview()
			return m, func() tea.Msg { return settingsCloseMsg{Saved: false} }
		case msg.String() == "ctrl+s":
			return m, m.saveSettings()
		case msg.String() == "down" || msg.String() == "j":
			if m.form != nil {
				focused := m.form.GetFocusedField()
				if focused != nil && focused.GetKey() != "save" {
					cmd := m.form.NextField()
					return m, cmd
				}
			}
			return m, nil
		case msg.String() == "up" || msg.String() == "k":
			if m.form != nil {
				focused := m.form.GetFocusedField()
				if focused != nil && focused.GetKey() != "lang" {
					cmd := m.form.PrevField()
					return m, cmd
				}
			}
			return m, nil
		case msg.Type == tea.KeyTab || msg.String() == "tab":
			if m.form != nil {
				focused := m.form.GetFocusedField()
				if focused != nil {
					if focused.GetKey() == "save" {
						for m.form.GetFocusedField().GetKey() != "lang" {
							m.form.PrevField()
						}
						return m, nil
					}
					cmd := m.form.NextField()
					return m, cmd
				}
			}
			return m, nil
		case msg.Type == tea.KeyShiftTab || msg.String() == "shift+tab" || msg.String() == "backtab":
			if m.form != nil {
				focused := m.form.GetFocusedField()
				if focused != nil {
					if focused.GetKey() == "lang" {
						for m.form.GetFocusedField().GetKey() != "save" {
							m.form.NextField()
						}
						return m, nil
					}
					cmd := m.form.PrevField()
					return m, cmd
				}
			}
			return m, nil
		case msg.Type == tea.KeyEnter || msg.String() == "enter":
			if m.form != nil {
				focused := m.form.GetFocusedField()
				if focused != nil && focused.GetKey() != "save" {
					cmd := m.form.NextField()
					return m, cmd
				}
			}
			// When focused on "save", pass Enter through to m.form.Update to submit!
		}
	}

	if m.form == nil {
		return m, nil
	}

	formModel, cmd := m.form.Update(msg)
	if f, ok := formModel.(*huh.Form); ok {
		m.form = f
	}

	// Live preview theme if user changed theme value
	if m.themeVal != m.prevTheme {
		m.prevTheme = m.themeVal
		th := theme.GetTheme(m.themeVal)
		m.styles = ApplyTheme(th)
		m.form.WithTheme(th.HuhTheme())
	}

	// Live preview language: rebuild the form in the newly selected language
	// so every label flips at once instead of only after saving. The previous
	// language is restored if the user cancels.
	if m.langVal != m.previewLang {
		m.applyLanguagePreview()
	}

	if m.form.State == huh.StateCompleted {
		if m.confirmSave {
			return m, m.saveSettings()
		}
		m.cancelled = true
		m.restoreLanguagePreview()
		return m, func() tea.Msg { return settingsCloseMsg{Saved: false} }
	}

	if m.form.State == huh.StateAborted {
		m.cancelled = true
		m.restoreLanguagePreview()
		return m, func() tea.Msg { return settingsCloseMsg{Saved: false} }
	}

	return m, cmd
}

func (m *settingsFormModel) saveSettings() tea.Cmd {
	return func() tea.Msg {
		m.appConfig.Language = m.langVal
		m.appConfig.Theme = m.themeVal
		enableUpdates := m.updateVal
		m.appConfig.CheckForUpdates = &enableUpdates
		m.appConfig.KeyBindings.DisableEscQuit = m.disableEscVal
		m.appConfig.Quiet = m.quietVal
		m.appConfig.FTPLayout = config.FTPLayout(m.ftpLayoutVal)
		m.appConfig.SFTPLayout = config.SFTPLayout(m.sftpLayoutVal)
		m.appConfig.WebDAVLayout = config.WebDAVLayout(m.webdavLayoutVal)
		m.appConfig.S3Layout = config.S3Layout(m.s3LayoutVal)
		m.appConfig.SerialStartMode = config.NormalizeSerialStartMode(m.serialModeVal)
		m.appConfig.TelnetStartMode = config.NormalizeTelnetStartMode(m.telnetModeVal)

		if err := config.SaveAppConfig(&m.appConfig); err != nil {
			m.err = err.Error()
			return nil
		}
		m.err = ""
		i18n.Init(m.appConfig.Language)
		m.saved = true

		return settingsCloseMsg{
			Saved:     true,
			AppConfig: &m.appConfig,
		}
	}
}

func (m *settingsFormModel) View() string {
	formView := ""
	if m.form != nil {
		formView = m.form.View()
	}

	boxWidth := m.width - 4
	if boxWidth < 20 {
		boxWidth = 20
	}

	container := m.styles.FormContainer
	// On compact heights (<24), use 0 vertical padding so content & borders fit comfortably
	if m.height < 24 {
		container = container.Padding(0, 1)
	}

	innerW := boxWidth - container.GetHorizontalFrameSize()
	if innerW < 10 {
		innerW = 10
	}
	header := m.styles.Header.Width(innerW).Render(i18n.T("settings.title"))

	helpText := i18n.T("settings.help")
	helpStyle := m.styles.HelpText
	if m.err != "" {
		helpText = "❌ " + m.err
		helpStyle = m.styles.ErrorText
	}
	help := helpStyle.Width(innerW).Render(helpText)

	frameH := container.GetVerticalFrameSize()
	headerH := lipgloss.Height(header)
	helpH := lipgloss.Height(help)

	// Leave 1 line breathing room at bottom so bottom border is never on terminal edge
	targetBoxH := m.height
	if m.height >= 14 {
		targetBoxH = m.height - 1
	}

	// Overhead: container border/padding + header + help + 2 empty separator lines
	overhead := frameH + headerH + helpH + 2
	availableH := targetBoxH - overhead
	if availableH < 2 {
		availableH = 2
	}

	formH := lipgloss.Height(formView)
	var bodyView string
	if formH <= availableH {
		bodyView = formView
	} else {
		m.viewport.Width = innerW
		m.viewport.Height = availableH
		m.viewport.SetContent(formView)

		// Auto-scroll viewport to keep focused field in view
		if m.form != nil {
			focused := m.form.GetFocusedField()
			if focused != nil {
				key := focused.GetKey()
				var titleKey string
				switch key {
				case "lang":
					titleKey = i18n.T("settings.lang_label")
				case "theme":
					titleKey = i18n.T("settings.theme_label")
				case "update":
					titleKey = i18n.T("settings.update_label")
				case "esc":
					titleKey = i18n.T("settings.esc_quit_label")
				case "quiet":
					titleKey = i18n.T("settings.quiet_label")
				case "ftp":
					titleKey = i18n.T("settings.ftp_layout_label")
				case "sftp":
					titleKey = i18n.T("settings.sftp_layout_label")
				case "webdav":
					titleKey = i18n.T("settings.webdav_layout_label")
				case "s3":
					titleKey = i18n.T("settings.s3_layout_label")
				case "serial_mode":
					titleKey = i18n.T("settings.serial_mode_label")
				case "telnet_mode":
					titleKey = i18n.T("settings.telnet_mode_label")
				case "save":
					titleKey = i18n.T("settings.save_prompt")
				}

				if titleKey != "" {
					lines := strings.Split(formView, "\n")
					for idx, line := range lines {
						if strings.Contains(line, titleKey) {
							if idx < m.viewport.YOffset {
								m.viewport.SetYOffset(idx)
							} else if idx+2 >= m.viewport.YOffset+availableH {
								m.viewport.SetYOffset(idx + 3 - availableH)
							}
							break
						}
					}
				}
			}
		}
		bodyView = m.viewport.View()
	}

	content := lipgloss.JoinVertical(
		lipgloss.Left,
		header,
		"",
		bodyView,
		"",
		help,
	)

	box := alignJetBrainsBox(container.Width(boxWidth).Render(content))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Top, box)
}

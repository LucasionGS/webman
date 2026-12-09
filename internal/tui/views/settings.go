package views

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
	"github.com/LucasionGS/webman/internal/update"
)

var settingsKeys = struct {
	Up, Down, Edit, Analyze, Update, Refresh, Back key.Binding
}{
	Up:      key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:    key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	Edit:    key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "edit")),
	Analyze: key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "re-run analysis")),
	Update:  key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "check for updates")),
	Refresh: key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "reload")),
	Back:    key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),
}

// Messages of the Settings view.
type (
	settingSavedMsg struct {
		key, old string
		err      error
	}
	analysisMsg struct {
		res *analyze.Result
		err error
	}
)

// settingRow is one line of the settings list: a section header or a key.
type settingRow struct {
	header string // set for section headers
	info   config.KeyInfo
}

// Settings is the Settings view: every config key by section, editable inline with the validation of `webman config set`, plus the analysis.
type Settings struct {
	ctx ui.Context

	rows   []settingRow
	cursor int // index into rows (never a header)
	offset int

	editing bool
	input   *ui.Input
	editErr string

	analysis       *analyze.Result // shown instead of the list
	analysisScroll int
}

var _ ui.View = (*Settings)(nil)

// NewSettings creates the Settings view.
func NewSettings(ctx ui.Context) *Settings {
	return &Settings{ctx: ctx, input: ui.NewInput("", 40)}
}

// ID implements ui.View.
func (v *Settings) ID() string { return "settings" }

// Title implements ui.View.
func (v *Settings) Title() string { return "Settings" }

// Init implements ui.View.
func (v *Settings) Init() tea.Cmd {
	v.editing = false
	v.analysis = nil
	v.load()
	return nil
}

// load rebuilds the rows from the live config, grouped by the first key segment.
func (v *Settings) load() {
	keep := ""
	if v.cursor < len(v.rows) {
		keep = v.rows[v.cursor].info.Key
	}
	v.rows = v.rows[:0]
	section := ""
	for _, k := range v.ctx.App.Config.Keys() {
		name := "General"
		if i := strings.Index(k.Key, "."); i > 0 {
			name = k.Key[:i]
		}
		if name != section {
			section = name
			v.rows = append(v.rows, settingRow{header: name})
		}
		v.rows = append(v.rows, settingRow{info: k})
	}
	v.cursor = v.firstKey()
	for i, r := range v.rows {
		if r.header == "" && r.info.Key == keep {
			v.cursor = i
		}
	}
}

// firstKey returns the index of the first selectable row.
func (v *Settings) firstKey() int {
	for i, r := range v.rows {
		if r.header == "" {
			return i
		}
	}
	return 0
}

// move moves the cursor to the next selectable row in direction dir (+1/-1).
func (v *Settings) move(dir int) {
	for i := v.cursor + dir; i >= 0 && i < len(v.rows); i += dir {
		if v.rows[i].header == "" {
			v.cursor = i
			return
		}
	}
}

// Update implements ui.View.
func (v *Settings) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		v.load()
	case settingSavedMsg:
		if msg.err != nil {
			// Put the old value back so memory matches the file.
			_ = v.ctx.App.Config.Set(msg.key, msg.old)
			v.load()
			return v, ui.Err(msg.err)
		}
		v.load()
		info, _ := v.ctx.App.Config.Lookup(msg.key)
		return v, ui.Status(fmt.Sprintf("Set %s to %s.", msg.key, quoteEmpty(info.Value)))
	case analysisMsg:
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.analysis = msg.res
		v.analysisScroll = 0
	case tea.PasteMsg:
		if v.editing {
			v.input.Update(msg)
		}
	case tea.KeyPressMsg:
		switch {
		case v.editing:
			return v, v.editKey(msg)
		case v.analysis != nil:
			v.analysisKey(msg)
		default:
			return v, v.listKey(msg)
		}
	}
	return v, nil
}

func quoteEmpty(s string) string {
	if s == "" {
		return `""`
	}
	return s
}

// listKey handles keys on the settings list.
func (v *Settings) listKey(msg tea.KeyPressMsg) tea.Cmd {
	k := settingsKeys
	switch {
	case key.Matches(msg, k.Up):
		v.move(-1)
	case key.Matches(msg, k.Down):
		v.move(1)
	case key.Matches(msg, k.Edit):
		return v.startEdit()
	case key.Matches(msg, k.Analyze):
		return v.analyze()
	case key.Matches(msg, k.Update):
		return v.checkUpdate()
	case key.Matches(msg, k.Refresh):
		v.load()
	}
	return nil
}

// analysisKey scrolls or closes the analysis page.
func (v *Settings) analysisKey(msg tea.KeyPressMsg) {
	k := settingsKeys
	switch {
	case key.Matches(msg, k.Back):
		v.analysis = nil
	case key.Matches(msg, k.Up):
		v.analysisScroll = max(0, v.analysisScroll-1)
	case key.Matches(msg, k.Down):
		v.analysisScroll++
	case msg.String() == "pgup":
		v.analysisScroll = max(0, v.analysisScroll-10)
	case msg.String() == "pgdown":
		v.analysisScroll += 10
	}
}

// startEdit opens the inline editor on the selected key; booleans toggle directly.
func (v *Settings) startEdit() tea.Cmd {
	if v.cursor >= len(v.rows) || v.rows[v.cursor].header != "" {
		return nil
	}
	info := v.rows[v.cursor].info
	if info.Type == "bool" {
		return v.commit(map[bool]string{true: "false", false: "true"}[info.Value == "true"])
	}
	v.editing = true
	v.editErr = ""
	v.input.SetValue(info.Value)
	return nil
}

// editKey handles typing in the inline editor.
func (v *Settings) editKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		return v.commit(v.input.Value())
	case "esc":
		v.editing = false
		v.editErr = ""
	default:
		v.input.Update(msg)
		v.editErr = ""
	}
	return nil
}

// commit validates value with config.Set (same rules as `webman config set`) and saves config.yaml in a command.
func (v *Settings) commit(value string) tea.Cmd {
	cfg := v.ctx.App.Config
	info := v.rows[v.cursor].info
	if err := cfg.Set(info.Key, value); err != nil {
		msg, _, hint := ui.ErrorParts(err)
		v.editErr = msg
		if hint != "" {
			v.editErr += " " + hint
		}
		return nil
	}
	v.editing = false
	v.editErr = ""
	v.load()
	a := v.ctx.App
	return func() tea.Msg {
		return settingSavedMsg{key: info.Key, old: info.Value, err: a.SaveConfig()}
	}
}

// analyze re-runs the first-run analysis and shows the result with evidence.
func (v *Settings) analyze() tea.Cmd {
	a := v.ctx.App
	var res *analyze.Result
	return ui.Msg(ui.TaskMsg{
		Title: "Analyzing the nginx setup",
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step("Reading the nginx configuration...")
			res, err = a.Analyzer.Run(ctx, analyze.Options{UseSudo: true})
			return err
		},
		Done: func(err error) tea.Msg { return analysisMsg{res: res, err: err} },
	})
}

// checkUpdate compares the running version with the latest release and
// reports the outcome in the status bar. Installing stays a CLI action
// (`webman update`), since it replaces the running binary.
func (v *Settings) checkUpdate() tea.Cmd {
	a := v.ctx.App
	var res *update.CheckResult
	return ui.Msg(ui.TaskMsg{
		Title: "Checking for updates",
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step("Asking GitHub for the latest webman release...")
			res, err = a.Update.Check(ctx)
			return err
		},
		Done: func(err error) tea.Msg {
			switch {
			case err != nil:
				return ui.ErrMsg{Err: err}
			case res.UpdateAvailable:
				return ui.StatusMsg{Text: fmt.Sprintf("webman %s is available (you have %s). Run `webman update` to install it.", res.Latest, res.Current)}
			}
			return ui.StatusMsg{Text: fmt.Sprintf("webman %s is up to date.", res.Current)}
		},
	})
}

// Render implements ui.View.
func (v *Settings) Render(width, height int) string {
	t := v.ctx.Theme
	if v.analysis != nil {
		shown, off := ui.Window(analysisLines(t, v.analysis, width), v.analysisScroll, max(1, height-2))
		v.analysisScroll = off
		head := t.Title.Render("Analysis") + t.Muted.Render("  (esc closes, up/down scrolls)")
		return head + "\n\n" + strings.Join(shown, "\n")
	}

	keyW := 12
	for _, r := range v.rows {
		keyW = max(keyW, len(r.info.Key))
	}
	keyW = min(keyW, max(14, width/2-2))
	errLines := 0
	if v.editing && v.editErr != "" {
		errLines = len(ui.Wrap(v.editErr, width-2))
	}
	room := max(3, height-1-errLines)
	v.offset = ui.KeepVisible(v.offset, v.cursor, room)
	v.offset = max(0, min(v.offset, len(v.rows)-room))

	var lines []string
	for i := v.offset; i < min(len(v.rows), v.offset+room); i++ {
		r := v.rows[i]
		if r.header != "" {
			lines = append(lines, t.Title.Render(r.header))
			continue
		}
		label := ui.PadRight(r.info.Key, keyW)
		var value string
		switch {
		case i == v.cursor && v.editing:
			v.input.Width = max(10, width-keyW-5)
			value = v.input.View(t)
		default:
			value = ui.Truncate(quoteEmpty(r.info.Value), width-keyW-4)
		}
		line := "  " + label + "  " + value
		if i == v.cursor && !v.editing {
			line = t.Selected.Render(ui.PadRight(ui.Plain(line), width))
		} else if i == v.cursor {
			line = "  " + t.Accent.Render(label) + "  " + value
		} else {
			line = "  " + t.Muted.Render(label) + "  " + value
		}
		lines = append(lines, line)
	}
	if v.editing && v.editErr != "" {
		for len(lines) < height-errLines {
			lines = append(lines, "")
		}
		for _, l := range ui.Wrap(v.editErr, width-2) {
			lines = append(lines, t.Error.Render("✗ "+l))
		}
	}
	return strings.Join(lines, "\n")
}

// Keys implements ui.View.
func (v *Settings) Keys() []key.Binding {
	k := settingsKeys
	switch {
	case v.analysis != nil:
		return []key.Binding{k.Back, k.Up, k.Down}
	case v.editing:
		return []key.Binding{key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "save")), key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))}
	}
	return []key.Binding{k.Up, k.Down, k.Edit, k.Analyze, k.Update, k.Refresh}
}

// Commands implements ui.View.
func (v *Settings) Commands() []ui.Command {
	return []ui.Command{
		{Title: "Settings: edit selected", Run: v.startEdit},
		{Title: "Settings: re-run analysis", Run: v.analyze},
		{Title: "Settings: check for webman updates", Run: v.checkUpdate},
	}
}

// Capturing implements ui.View.
func (v *Settings) Capturing() bool { return v.editing }

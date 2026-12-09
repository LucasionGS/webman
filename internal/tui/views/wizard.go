package views

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

type wizardPhase int

const (
	phaseAnalyzing wizardPhase = iota
	phaseFailed                // the analysis failed
	phaseSteps
	phaseSaving
)

type stepKind int

const (
	stepIntro stepKind = iota
	stepSetting
	stepSuggestion
	stepSummary
)

// wizardStep is one screen of the wizard.
type wizardStep struct {
	kind  stepKind
	key   string // config key (settings)
	label string
	def   analyze.Value[string]
	sugg  analyze.Suggestion
}

// Messages of the wizard.
type (
	wizardAnalyzedMsg struct {
		res *analyze.Result
		err error
	}
	wizardSavedMsg struct {
		out *app.InitResult
		err error
	}
)

var wizardKeys = struct {
	Next, Back, Skip, Yes, No key.Binding
}{
	Next: key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "accept")),
	Back: key.NewBinding(key.WithKeys("esc", "shift+tab"), key.WithHelp("esc", "back")),
	Skip: key.NewBinding(key.WithKeys("ctrl+a"), key.WithHelp("ctrl+a", "accept all defaults")),
	Yes:  key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "yes")),
	No:   key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "no")),
}

// Wizard is the first-run init wizard: it analyses the host, walks through
// every detected setting with its evidence (accept or edit), offers the
// suggestions, and saves through App.Init.
type Wizard struct {
	ctx ui.Context

	phase wizardPhase
	err   error
	res   *analyze.Result

	idx    int
	values map[string]string // edited value per config key
	accept map[string]bool   // accepted suggestion IDs
	input  *ui.Input
	inErr  string
}

var _ ui.View = (*Wizard)(nil)

// NewWizard creates the first-run wizard.
func NewWizard(ctx ui.Context) *Wizard {
	return &Wizard{ctx: ctx, values: map[string]string{}, accept: map[string]bool{}, input: ui.NewInput("", 50)}
}

// ID implements ui.View.
func (v *Wizard) ID() string { return "wizard" }

// Title implements ui.View.
func (v *Wizard) Title() string { return "Setup" }

// Init implements ui.View.
func (v *Wizard) Init() tea.Cmd {
	v.phase = phaseAnalyzing
	a := v.ctx.App
	var res *analyze.Result
	return ui.Msg(ui.TaskMsg{
		Title: "Analyzing the nginx setup",
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step("Reading the nginx configuration, PHP, certbot and MySQL...")
			res, err = a.Analyzer.Run(ctx, analyze.Options{UseSudo: true})
			return err
		},
		Done: func(err error) tea.Msg { return wizardAnalyzedMsg{res: res, err: err} },
	})
}

// steps builds the screens from the analysis. The directory steps depend on the chosen layout, like the CLI wizard.
func (v *Wizard) steps() []wizardStep {
	if v.res == nil {
		return nil
	}
	r := v.res
	set := func(k, label string, val analyze.Value[string]) wizardStep {
		return wizardStep{kind: stepSetting, key: k, label: label, def: val}
	}
	steps := []wizardStep{{kind: stepIntro}}
	steps = append(steps, set("nginx.layout", "Vhost layout (sites, confd or custom)", r.Layout.Layout))
	layout := r.Layout.Layout.Value
	if val, ok := v.values["nginx.layout"]; ok {
		layout = val
	}
	if layout == config.LayoutSites {
		steps = append(steps,
			set("nginx.available_dir", "Directory holding vhost files", r.Layout.AvailableDir),
			set("nginx.enabled_dir", "Directory holding the enable symlinks", r.Layout.EnabledDir))
	} else {
		steps = append(steps, set("nginx.sites_dir", "Directory holding vhost files", r.Layout.SitesDir))
	}
	steps = append(steps,
		set("nginx.naming", "Vhost file name pattern", r.Layout.Naming),
		set("web.root", "Web root for new sites", r.WebRoot),
		set("logs.access_pattern", "Access log path for new sites", r.AccessPattern),
		set("logs.error_pattern", "Error log path for new sites", r.ErrorPattern),
		set("web.user", "Web server user", r.User),
		set("web.group", "Web server group", r.Group),
		set("php.socket_pattern", "PHP-FPM socket path", r.PHP.SocketPattern),
	)
	if r.Certbot.Email.Found {
		steps = append(steps, set("certbot.email", "Certbot account email", r.Certbot.Email))
	}
	for _, s := range r.Suggestions {
		if s.ID != analyze.SuggestInstall {
			steps = append(steps, wizardStep{kind: stepSuggestion, sugg: s})
		}
	}
	return append(steps, wizardStep{kind: stepSummary})
}

// value returns the current value of a setting step.
func (v *Wizard) value(s wizardStep) string {
	if val, ok := v.values[s.key]; ok {
		return val
	}
	return s.def.Value
}

// enter prepares the input for the step at v.idx.
func (v *Wizard) enter() {
	v.inErr = ""
	steps := v.steps()
	if v.idx < len(steps) && steps[v.idx].kind == stepSetting {
		v.input.SetValue(v.value(steps[v.idx]))
	}
}

// Update implements ui.View.
func (v *Wizard) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case wizardAnalyzedMsg:
		if msg.err != nil {
			v.phase, v.err = phaseFailed, msg.err
			return v, ui.Err(msg.err)
		}
		v.res, v.phase, v.idx = msg.res, phaseSteps, 0
		v.enter()
	case wizardSavedMsg:
		if msg.err != nil {
			v.phase = phaseSteps
			return v, ui.Err(msg.err)
		}
		text := "Wrote " + msg.out.ConfigFile + "."
		if len(msg.out.Applied) > 0 {
			text += " Applied: " + strings.Join(msg.out.Applied, ", ") + "."
		}
		return v, ui.Msg(ui.WizardDoneMsg{Text: text})
	case tea.PasteMsg:
		v.input.Update(msg)
	case tea.KeyPressMsg:
		return v, v.key(msg)
	}
	return v, nil
}

// key handles a key press for the current step.
func (v *Wizard) key(msg tea.KeyPressMsg) tea.Cmd {
	k := wizardKeys
	if v.phase == phaseFailed {
		if key.Matches(msg, k.Next) {
			return v.Init()
		}
		return nil
	}
	if v.phase != phaseSteps {
		return nil
	}
	steps := v.steps()
	if v.idx >= len(steps) {
		return nil
	}
	step := steps[v.idx]

	if key.Matches(msg, k.Skip) && step.kind != stepSummary {
		// Finish with the detected values: skip to the suggestions.
		v.idx = len(steps) - 1
		for i, s := range steps {
			if s.kind == stepSuggestion {
				v.idx = i
				break
			}
		}
		v.enter()
		return nil
	}
	if key.Matches(msg, k.Back) {
		if v.idx > 0 {
			v.idx--
			v.enter()
		}
		return nil
	}

	switch step.kind {
	case stepIntro:
		if key.Matches(msg, k.Next) {
			v.next()
		}
	case stepSetting:
		if key.Matches(msg, k.Next) {
			val := strings.TrimSpace(v.input.Value())
			if err := config.Defaults().Set(step.key, val); err != nil {
				m, _, hint := ui.ErrorParts(err)
				v.inErr = strings.TrimSpace(m + " " + hint)
				return nil
			}
			if val == step.def.Value {
				delete(v.values, step.key)
			} else {
				v.values[step.key] = val
			}
			v.next()
			return nil
		}
		v.input.Update(msg)
		v.inErr = ""
	case stepSuggestion:
		switch {
		case key.Matches(msg, k.Yes):
			v.accept[step.sugg.ID] = true
			v.next()
		case key.Matches(msg, k.No), key.Matches(msg, k.Next):
			delete(v.accept, step.sugg.ID)
			v.next()
		}
	case stepSummary:
		if key.Matches(msg, k.Next) {
			return v.save()
		}
	}
	return nil
}

// next moves to the following step.
func (v *Wizard) next() {
	if v.idx < len(v.steps())-1 {
		v.idx++
	}
	v.enter()
}

// request builds the App.Init request from the answers.
func (v *Wizard) request() app.InitRequest {
	req := app.InitRequest{Result: v.res, UseSudo: true, Overrides: map[string]string{}}
	for k, val := range v.values {
		req.Overrides[k] = val
	}
	for _, s := range v.res.Suggestions {
		if v.accept[s.ID] {
			req.Accept = append(req.Accept, s.ID)
		}
	}
	return req
}

// save writes the config (and applies accepted suggestions) through App.Init in the task modal.
func (v *Wizard) save() tea.Cmd {
	v.phase = phaseSaving
	a := v.ctx.App
	req := v.request()
	var out *app.InitResult
	return ui.Msg(ui.TaskMsg{
		Title: "Writing the configuration",
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step("Writing " + a.Paths.ConfigFile + "...")
			out, err = a.Init(ctx, req)
			return err
		},
		Done: func(err error) tea.Msg { return wizardSavedMsg{out: out, err: err} },
	})
}

// Render implements ui.View.
func (v *Wizard) Render(width, height int) string {
	t := v.ctx.Theme
	switch v.phase {
	case phaseAnalyzing, phaseSaving:
		return t.Title.Render("First-run setup") + "\n\n" + t.Muted.Render("Working...")
	case phaseFailed:
		return t.Title.Render("First-run setup") + "\n\n" + t.Error.Render("The analysis failed.") + "\n" +
			t.Muted.Render("Press enter to try again, or q to quit.")
	}

	steps := v.steps()
	step := steps[v.idx]
	head := t.Title.Render("First-run setup") + t.Muted.Render(fmt.Sprintf("  step %d of %d", v.idx+1, len(steps)))
	lines := []string{head, ""}

	switch step.kind {
	case stepIntro:
		lines = append(lines, ui.Wrap("webman is not configured yet. It looked at your system and detected the settings below. For each one you can accept the detected value or edit it.", width)...)
		lines = append(lines, "", t.Muted.Render(fmt.Sprintf("System: %s (%s)", v.res.OS.PrettyName, v.res.OS.Family)))
		if !v.res.Nginx.Installed {
			lines = append(lines, "", t.Warn.Render("nginx is not installed."))
			if v.res.Nginx.InstallHint != "" {
				lines = append(lines, ui.Wrap("Install it with: "+v.res.Nginx.InstallHint, width)...)
			}
		} else if v.res.Nginx.Version.Value != "" {
			lines = append(lines, t.Muted.Render("nginx "+v.res.Nginx.Version.Value+" at "+v.res.Nginx.Binary.Value))
		}
		for _, w := range v.res.Warnings {
			lines = append(lines, ui.Wrap(t.Warn.Render("! ")+w, width)...)
		}
		lines = append(lines, "", t.Muted.Render("Press enter to start. ctrl+a accepts every detected value."))
	case stepSetting:
		lines = append(lines, t.Accent.Render(step.label), t.Muted.Render(ui.Truncate(step.key, width)), "")
		evidence := step.def.Evidence
		if len(evidence) == 0 {
			lines = append(lines, t.Muted.Render("  No evidence recorded."))
		}
		for i, ev := range evidence {
			if i == 3 {
				lines = append(lines, t.Muted.Render(fmt.Sprintf("  ... and %d more", len(evidence)-3)))
				break
			}
			lines = append(lines, ui.Wrap(t.Muted.Render("  ↳ ")+evidenceText([]analyze.Evidence{ev}, step.def.Found), width-2)...)
		}
		v.input.Width = max(10, width-4)
		lines = append(lines, "", t.Accent.Render("> ")+v.input.View(t))
		if v.inErr != "" {
			lines = append(lines, "")
			for _, l := range ui.Wrap(v.inErr, width-2) {
				lines = append(lines, t.Error.Render("✗ "+l))
			}
		}
	case stepSuggestion:
		lines = append(lines, t.Accent.Render("Suggestion"), "")
		lines = append(lines, ui.Wrap(step.sugg.Message, width)...)
		lines = append(lines, "", t.Muted.Render("y to apply, n or enter to skip. Applying it changes nginx files and needs sudo."))
	case stepSummary:
		lines = append(lines, t.Accent.Render("Ready to write "+v.ctx.App.Paths.ConfigFile), "")
		keys := make([]string, 0, len(v.values))
		for k := range v.values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			lines = append(lines, t.Muted.Render("Every detected value is accepted unchanged."))
		}
		for _, k := range keys {
			lines = append(lines, ui.Truncate("  "+t.Muted.Render(ui.PadRight(k, 24))+v.values[k], width))
		}
		for _, s := range v.res.Suggestions {
			if v.accept[s.ID] {
				lines = append(lines, "  "+t.Muted.Render("apply")+" "+s.ID)
			}
		}
		lines = append(lines, "", t.Muted.Render("Press enter to save, esc to go back."))
	}
	return strings.Join(lines, "\n")
}

// Keys implements ui.View.
func (v *Wizard) Keys() []key.Binding {
	k := wizardKeys
	if v.phase != phaseSteps {
		return []key.Binding{k.Next}
	}
	steps := v.steps()
	if v.idx < len(steps) {
		switch steps[v.idx].kind {
		case stepSuggestion:
			return []key.Binding{k.Yes, k.No, k.Back}
		case stepSummary:
			return []key.Binding{key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "save")), k.Back}
		}
	}
	return []key.Binding{k.Next, k.Back, k.Skip}
}

// Commands implements ui.View.
func (v *Wizard) Commands() []ui.Command { return nil }

// Capturing implements ui.View: the setting steps edit text.
func (v *Wizard) Capturing() bool {
	if v.phase != phaseSteps {
		return false
	}
	steps := v.steps()
	return v.idx < len(steps) && steps[v.idx].kind == stepSetting
}

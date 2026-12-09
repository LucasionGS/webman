package views

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/templates"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

type flowStep int

const (
	flowBasics  flowStep = iota // domain, aliases, template
	flowVars                    // the template's variables
	flowOptions                 // enable / init / cert / dns
	flowResult                  // what was created
)

// Messages of the new-site flow.
type (
	flowVarsMsg struct {
		tpl      *templates.Template
		defaults map[string]string
		err      error
	}
	flowDoneMsg struct {
		res *app.CreateSiteResult
		err error
	}
)

// newSiteFlow is the multi-step "new site" dialog: domain, template, variables, options, then a task that runs App.CreateSite.
type newSiteFlow struct {
	step    flowStep
	form    *ui.Form
	loading bool

	domain  string
	aliases []string
	tpl     *templates.Template
	avail   templates.Availability
	vars    map[string]string

	res *app.CreateSiteResult
	err error
}

// startFlow opens the first step. Only usable templates are offered.
func (v *Templates) startFlow() tea.Cmd {
	var refs []string
	def := v.ctx.App.Config.Templates.Default
	if l := v.selected(); l != nil && v.page != pageSources {
		def = l.Template.Ref
	}
	for _, l := range v.list {
		if l.Availability.Status != templates.Unavailable && !l.Shadowed {
			refs = append(refs, l.Template.Ref)
		}
	}
	if len(refs) == 0 {
		return ui.Err(apperr.Failed("No template is usable here.").WithHint("Install the missing tools listed in the Templates view, or add a template source."))
	}
	if !strings.Contains(def, "/") {
		for _, r := range refs {
			if strings.HasSuffix(r, "/"+def) {
				def = r
			}
		}
	}
	domain := ui.Text("domain", "Domain", "", "e.g. example.com")
	domain.Required = true
	v.page = pageList
	v.flow = &newSiteFlow{form: ui.NewForm("New site",
		domain,
		ui.Text("aliases", "Aliases", "", "extra server names, comma separated (optional)"),
		ui.Choice("template", "Template", refs, def),
	)}
	return nil
}

func (f *newSiteFlow) capturing() bool { return f.step != flowResult && f.form != nil }

func (f *newSiteFlow) keys() []key.Binding {
	if f.step == flowResult {
		return []key.Binding{key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open Sites")), key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "close"))}
	}
	return nil
}

// update handles messages while the flow is open.
func (f *newSiteFlow) update(v *Templates, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case flowVarsMsg:
		f.loading = false
		if msg.err != nil {
			return ui.Err(msg.err)
		}
		f.tpl = msg.tpl
		f.avail = v.ctx.App.Templates.Availability(msg.tpl)
		if len(msg.tpl.Variables) == 0 {
			f.openOptions(v)
			return nil
		}
		var fields []*ui.Field
		for _, vr := range msg.tpl.Variables {
			label := vr.Prompt
			if label == "" {
				label = vr.Name
			}
			var fl *ui.Field
			if len(vr.Choices) > 0 {
				fl = ui.Choice(vr.Name, label, vr.Choices, msg.defaults[vr.Name])
			} else {
				hint := "optional"
				if vr.Required {
					hint = "required"
				}
				fl = ui.Text(vr.Name, label, msg.defaults[vr.Name], hint)
				fl.Required = vr.Required
			}
			fields = append(fields, fl)
		}
		f.step, f.form = flowVars, ui.NewForm("Variables of "+msg.tpl.Ref, fields...)
	case flowDoneMsg:
		f.res, f.err, f.step, f.form = msg.res, msg.err, flowResult, nil
	case tea.PasteMsg:
		if f.form != nil {
			f.form.Update(msg)
		}
	case tea.KeyPressMsg:
		if f.step == flowResult {
			switch msg.String() {
			case "enter":
				v.flow = nil
				return ui.Msg(ui.SwitchViewMsg{ID: "sites"})
			case "esc":
				v.flow = nil
				return v.reload()
			}
			return nil
		}
		if f.loading || f.form == nil {
			return nil
		}
		submit, cancel := f.form.Update(msg)
		switch {
		case cancel:
			v.flow = nil
		case submit:
			if p := f.form.Validate(); p != "" {
				f.form.Err = p
				return nil
			}
			return f.submit(v)
		}
	}
	return nil
}

// submit advances to the next step.
func (f *newSiteFlow) submit(v *Templates) tea.Cmd {
	switch f.step {
	case flowBasics:
		f.domain = f.form.Value("domain")
		f.aliases = nil
		for _, a := range strings.FieldsFunc(f.form.Value("aliases"), func(r rune) bool { return r == ',' || r == ' ' }) {
			f.aliases = append(f.aliases, a)
		}
		f.loading = true
		return f.loadVars(v, f.form.Value("template"))
	case flowVars:
		f.vars = map[string]string{}
		for _, vr := range f.tpl.Variables {
			f.vars[vr.Name] = f.form.Value(vr.Name)
		}
		f.openOptions(v)
	case flowOptions:
		return f.run(v)
	}
	return nil
}

// loadVars resolves the template and the default value of each variable (what the CLI would prompt with).
func (f *newSiteFlow) loadVars(v *Templates, ref string) tea.Cmd {
	a, ctx, domain, aliases := v.ctx.App, v.ctx.Ctx, f.domain, f.aliases
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			out := flowVarsMsg{}
			out.err = ui.Guard(func() error {
				t, err := a.Templates.Get(ctx, ref)
				if err != nil {
					return err
				}
				rc, err := a.Templates.NewContext(ctx, domain, aliases)
				if err != nil {
					return err
				}
				// Capture the defaults. A required variable without a default is filled with a stand-in so resolving can finish.
				blank := map[string]bool{}
				defaults, err := a.Templates.ResolveVars(t, rc, nil, func(vr templates.Variable, def string) (string, error) {
					if def == "" && vr.Required {
						blank[vr.Name] = true
						if len(vr.Choices) > 0 {
							return vr.Choices[0], nil
						}
						return "_", nil
					}
					return def, nil
				})
				if err != nil {
					return err
				}
				for name := range blank {
					defaults[name] = ""
				}
				out.tpl, out.defaults = t, defaults
				return nil
			})
			return out
		}
	})
}

// openOptions shows the toggles; cert and DNS only exist when those services are usable.
func (f *newSiteFlow) openOptions(v *Templates) {
	a := v.ctx.App
	var fields []*ui.Field
	fields = append(fields, ui.Toggle("enable", "Enable", true, "link the site into the enabled directory and reload nginx"))
	if len(f.tpl.Init) > 0 || f.tpl.Database != nil || f.tpl.Requires.Init != nil {
		hint := "create the web root, copy files, run the init steps and provision the database"
		if f.avail.Status == templates.VhostOnly {
			hint = "needs " + strings.Join(f.avail.MissingInit, ", ") + " (not installed)"
		}
		fields = append(fields, ui.Toggle("init", "Init", false, hint))
	}
	if ok, _ := a.Certs.Installed(); ok {
		fields = append(fields, ui.Toggle("cert", "Certificate", false, "issue a Let's Encrypt certificate (enables the site)"))
	}
	if a.DNS.Enabled() {
		fields = append(fields, ui.Toggle("dns", "DNS record", false, "create an A record for this server first"))
		if a.DNS.Capabilities().Proxied {
			fields = append(fields, ui.Toggle("proxied", "Proxied", a.Config.DNS.Proxied, "proxy the DNS record"))
		}
	}
	f.step, f.form = flowOptions, ui.NewForm(fmt.Sprintf("Create %s from %s", f.domain, f.tpl.Ref), fields...)
}

// run creates the site in the task modal with streamed output.
func (f *newSiteFlow) run(v *Templates) tea.Cmd {
	req := app.CreateSiteRequest{
		Domain:   f.domain,
		Aliases:  f.aliases,
		Template: f.tpl.Ref,
		Vars:     f.vars,
		Enable:   f.form.On("enable"),
		Init:     f.form.On("init"),
		Cert:     f.form.On("cert"),
		DNS:      f.form.On("dns"),
	}
	if f.form.Field("proxied") != nil {
		p := f.form.On("proxied")
		req.Proxied = &p
	}
	a := v.ctx.App
	var res *app.CreateSiteResult
	return ui.Msg(ui.TaskMsg{
		Title: "Creating " + req.Domain,
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			res, err = a.CreateSite(ctx, req, nil, sink)
			return err
		},
		Done: func(err error) tea.Msg { return flowDoneMsg{res: res, err: err} },
	})
}

// render draws the current step.
func (f *newSiteFlow) render(v *Templates, width, height int) string {
	t := v.ctx.Theme
	if f.loading {
		return t.Title.Render("New site") + "\n\n" + t.Muted.Render("Reading the template...")
	}
	if f.step != flowResult {
		return strings.Join(f.form.View(t, width), "\n")
	}
	var lines []string
	res := f.res
	switch {
	case f.err != nil && res != nil && res.Site != nil:
		lines = append(lines, t.Warn.Render(fmt.Sprintf("The site %s was created, but a later step failed.", res.Site.Name)))
		msg, _, hint := ui.ErrorParts(f.err)
		lines = append(lines, ui.Wrap(t.Error.Render("✗ ")+msg, width)...)
		if hint != "" {
			lines = append(lines, ui.Wrap(t.Accent.Render("→ ")+hint, width)...)
		}
	case f.err != nil:
		msg, detail, hint := ui.ErrorParts(f.err)
		lines = append(lines, t.Error.Render("The site was not created."))
		lines = append(lines, ui.Wrap(msg, width)...)
		for _, l := range strings.Split(detail, "\n") {
			if l != "" {
				lines = append(lines, t.Muted.Render("  "+ui.Truncate(l, width-2)))
			}
		}
		if hint != "" {
			lines = append(lines, ui.Wrap(t.Accent.Render("→ ")+hint, width)...)
		}
		lines = append(lines, "", t.Muted.Render("esc closes"))
		return strings.Join(lines, "\n")
	}
	if res != nil && res.Site != nil {
		state := "disabled"
		if res.Site.Enabled {
			state = "enabled"
		}
		if f.err == nil {
			lines = append(lines, t.OK.Render(fmt.Sprintf("Created site %s (%s) from %s.", res.Site.Name, state, res.Template)))
		}
		lines = append(lines, "", ui.Truncate(t.Muted.Render("Config  ")+res.Site.File, width))
		if res.Site.Root != "" {
			lines = append(lines, ui.Truncate(t.Muted.Render("Root    ")+res.Site.Root, width))
		}
		if res.DNS != nil && res.DNS.Record != nil {
			lines = append(lines, ui.Truncate(fmt.Sprintf("%s%s %s %s -> %s", t.Muted.Render("DNS     "), res.DNS.Action, res.DNS.Record.Type, res.DNS.Record.Name, res.DNS.Record.Content), width))
		}
		if res.Cert != nil {
			lines = append(lines, ui.Truncate(fmt.Sprintf("%s%s, valid until %s", t.Muted.Render("Cert    "), res.Cert.Name, res.Cert.NotAfter.Format("2006-01-02")), width))
		}
		if res.Database != nil {
			lines = append(lines, "", t.Warn.Render("Database created. The password is shown only once:"),
				"  "+t.Muted.Render("Database  ")+res.Database.Name,
				"  "+t.Muted.Render("User      ")+res.Database.User,
				"  "+t.Muted.Render("Password  ")+t.Accent.Render(res.Database.Password))
		}
		for _, w := range res.Warnings {
			lines = append(lines, ui.Wrap(t.Warn.Render("! ")+w, width)...)
		}
	}
	lines = append(lines, "", t.Muted.Render("enter opens Sites · esc closes"))
	return strings.Join(lines, "\n")
}

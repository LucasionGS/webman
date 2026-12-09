package views

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/certs"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// CERT_WARN_DAYS is the days left at or below which a certificate is shown in yellow.
const CERT_WARN_DAYS = 14

var certsKeys = struct {
	Up, Down, Issue, Install, Renew, RenewAll, Delete, Refresh key.Binding
}{
	Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	Issue:    key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "issue")),
	Install:  key.NewBinding(key.WithKeys("I"), key.WithHelp("I", "install into site")),
	Renew:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "renew")),
	RenewAll: key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "renew all")),
	Delete:   key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "delete")),
	Refresh:  key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
}

// certsLoadedMsg delivers the certificate list, the certbot status and the site names.
type certsLoadedMsg struct {
	certs  []certs.Cert
	status *certs.Status
	sites  []string
	err    error
}

// certsDoneMsg reports a finished issue, renew or delete.
type certsDoneMsg struct {
	text string
	info string // shown in a modal when set (what an install changed)
	err  error
}

// Certs is the Certs view: lineages and external certificates with days left, renewal timer, and issue/renew/delete.
type Certs struct {
	ctx     ui.Context
	grid    *ui.Grid
	certs   []certs.Cert
	status  *certs.Status
	sites   []string
	loading bool
	err     error
	form    *ui.Form
	install bool // the open form installs a lineage instead of issuing one
}

var _ ui.View = (*Certs)(nil)

// NewCerts creates the Certs view.
func NewCerts(ctx ui.Context) *Certs {
	v := &Certs{ctx: ctx}
	v.grid = ui.NewGrid(
		ui.GridCol{Title: "NAME", Min: 10, Max: 32, Flex: 1},
		ui.GridCol{Title: "DOMAINS", Min: 10, Max: 40, Flex: 2},
		ui.GridCol{Title: "DAYS", Min: 4, Right: true},
		ui.GridCol{Title: "STATUS", Min: 7},
		ui.GridCol{Title: "SITES", Min: 6, Max: 30, Flex: 1},
	)
	v.grid.Tone = func(row, col int) ui.Tone {
		if row >= len(v.certs) {
			return ui.ToneNormal
		}
		c := v.certs[row]
		switch {
		case c.External:
			return ui.ToneMuted
		case col != 2 && col != 3:
			return ui.ToneNormal
		case c.DaysLeft < 0 || c.Status == certs.StatusInvalid || c.Status == certs.StatusExpired:
			return ui.ToneError
		case c.DaysLeft <= CERT_WARN_DAYS:
			return ui.ToneWarn
		}
		return ui.ToneOK
	}
	return v
}

// ID implements ui.View.
func (v *Certs) ID() string { return "certs" }

// Title implements ui.View.
func (v *Certs) Title() string { return "Certs" }

// Init implements ui.View.
func (v *Certs) Init() tea.Cmd {
	v.form = nil
	return v.reload()
}

// reload fetches the certificates, the certbot status and the site names.
func (v *Certs) reload() tea.Cmd {
	v.loading = true
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			out := certsLoadedMsg{}
			out.err = ui.Guard(func() (err error) {
				out.certs, err = a.Certs.List(ctx)
				return err
			})
			if out.err != nil {
				return out
			}
			_ = ui.Guard(func() (err error) {
				out.status, err = a.Certs.Status(ctx, "")
				return err
			})
			if sites, err := a.Web.Sites(ctx); err == nil {
				for _, s := range sites {
					out.sites = append(out.sites, s.Name)
				}
			}
			return out
		}
	})
}

// selected returns the certificate under the cursor, or nil.
func (v *Certs) selected() *certs.Cert {
	if v.grid.Cursor < 0 || v.grid.Cursor >= len(v.certs) {
		return nil
	}
	return &v.certs[v.grid.Cursor]
}

// Update implements ui.View.
func (v *Certs) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.reload()
	case certsLoadedMsg:
		v.loading = false
		v.err = msg.err
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.certs, v.status, v.sites = msg.certs, msg.status, msg.sites
		rows := make([][]string, len(v.certs))
		for i, c := range v.certs {
			days, status := fmt.Sprint(c.DaysLeft), c.Status
			if c.External {
				days, status = "-", "external"
			}
			name := c.Name
			if c.Staging {
				name += " (staging)"
			}
			rows[i] = []string{name, strings.Join(c.Domains, ","), days, status, strings.Join(c.Sites, ",")}
		}
		v.grid.SetRows(rows)
	case certsDoneMsg:
		if msg.err != nil {
			return v, tea.Batch(ui.Err(msg.err), v.reload())
		}
		cmds := []tea.Cmd{ui.Status(msg.text), v.reload()}
		if msg.info != "" {
			cmds = append(cmds, ui.Msg(ui.InfoMsg{Title: "Certificate installed", Text: msg.info}))
		}
		return v, tea.Batch(cmds...)
	case tea.PasteMsg:
		if v.form != nil {
			v.form.Update(msg)
		}
	case tea.KeyPressMsg:
		if v.form != nil {
			return v, v.formKey(msg)
		}
		return v, v.listKey(msg)
	}
	return v, nil
}

func (v *Certs) listKey(msg tea.KeyPressMsg) tea.Cmd {
	k := certsKeys
	switch {
	case key.Matches(msg, k.Up):
		v.grid.Move(-1)
	case key.Matches(msg, k.Down):
		v.grid.Move(1)
	case key.Matches(msg, k.Issue):
		return v.openIssue()
	case key.Matches(msg, k.Install):
		return v.openInstall()
	case key.Matches(msg, k.Renew):
		return v.renew(false)
	case key.Matches(msg, k.RenewAll):
		return v.renew(true)
	case key.Matches(msg, k.Delete):
		return v.remove()
	case key.Matches(msg, k.Refresh):
		return v.reload()
	}
	return nil
}

// certbotMissing returns the install error when certbot is not installed.
func (v *Certs) certbotMissing() error {
	if ok, hint := v.ctx.App.Certs.Installed(); !ok {
		return apperr.Missing("certbot", hint)
	}
	return nil
}

// openIssue shows the issue form (site, method, email when none is configured).
func (v *Certs) openIssue() tea.Cmd {
	if err := v.certbotMissing(); err != nil {
		return ui.Err(err)
	}
	if len(v.sites) == 0 {
		return ui.Status("There are no sites to issue a certificate for.")
	}
	def := ""
	if c := v.selected(); c != nil && len(c.Sites) > 0 {
		def = c.Sites[0]
	}
	fields := []*ui.Field{ui.Choice("site", "Site", v.sites, def)}
	if v.ctx.App.Config.Certbot.Email == "" {
		f := ui.Text("email", "Email", "", "required, none is configured yet")
		f.Required = true
		fields = append(fields, f)
	}
	fields = append(fields,
		ui.Choice("method", "Method", []string{certs.MethodNginx, certs.MethodWebroot}, v.ctx.App.Config.Certbot.Method),
		ui.Toggle("noredirect", "No redirect", false, "do not add an http to https redirect"),
		ui.Toggle("staging", "Staging", false, "use the test CA"),
		ui.Toggle("dry", "Dry run", false, "test without saving a certificate"),
	)
	v.form, v.install = ui.NewForm("Issue a certificate", fields...), false
	return nil
}

// openInstall shows the install form: a site, the lineage to install (default: the selected one) and the redirect option.
func (v *Certs) openInstall() tea.Cmd {
	if len(v.sites) == 0 {
		return ui.Status("There are no sites to install a certificate into.")
	}
	site, name := "", ""
	if c := v.selected(); c != nil && !c.External {
		name = c.Name
		if len(c.Sites) > 0 {
			site = c.Sites[0]
		}
		for _, d := range c.Domains { // not installed yet: a site named after one of its domains
			if site == "" && slices.Contains(v.sites, d) {
				site = d
			}
		}
	}
	v.form, v.install = ui.NewForm("Install a certificate into a site",
		ui.Choice("site", "Site", v.sites, site),
		ui.Text("cert", "Certificate", name, "lineage name, empty = the one covering the site"),
		ui.Toggle("noredirect", "No redirect", false, "do not add an http to https redirect"),
	), true
	return nil
}

// installInto runs Install as a task and shows what it changed.
func (v *Certs) installInto(req certs.InstallRequest) tea.Cmd {
	a := v.ctx.App
	var res *certs.InstallResult
	return ui.Msg(ui.TaskMsg{
		Title: "Installing a certificate into " + req.Site,
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			res, err = a.Certs.Install(ctx, req, sink)
			return err
		},
		Done: func(err error) tea.Msg {
			out := certsDoneMsg{err: err}
			if res == nil {
				return out
			}
			out.text = fmt.Sprintf("Installed %s into %s.", res.Cert, res.Site)
			switch {
			case !res.Changed:
				out.text = fmt.Sprintf("%s already uses the certificate %s.", res.Site, res.Cert)
			default:
				out.info = strings.Join(res.Changes, "\n")
			}
			return out
		},
	})
}

// formKey handles the issue form.
func (v *Certs) formKey(msg tea.KeyPressMsg) tea.Cmd {
	submit, cancel := v.form.Update(msg)
	switch {
	case cancel:
		v.form = nil
	case submit:
		if problem := v.form.Validate(); problem != "" {
			v.form.Err = problem
			return nil
		}
		if v.install {
			req := certs.InstallRequest{Site: v.form.Value("site"), CertName: strings.TrimSpace(v.form.Value("cert")), NoRedirect: v.form.On("noredirect")}
			v.form = nil
			return v.installInto(req)
		}
		req := certs.IssueRequest{
			Site:       v.form.Value("site"),
			Method:     v.form.Value("method"),
			Email:      v.form.Value("email"),
			Staging:    v.form.On("staging"),
			DryRun:     v.form.On("dry"),
			NoRedirect: v.form.On("noredirect"),
		}
		v.form = nil
		return v.issue(req)
	}
	return nil
}

// issue runs certbot in the task modal.
func (v *Certs) issue(req certs.IssueRequest) tea.Cmd {
	a := v.ctx.App
	return ui.Msg(ui.TaskMsg{
		Title: "Issuing a certificate for " + req.Site,
		Run: func(ctx context.Context, sink progress.Sink) error {
			_, err := a.Certs.Issue(ctx, req, sink)
			return err
		},
		Done: func(err error) tea.Msg {
			text := "Issued a certificate for " + req.Site + "."
			if req.DryRun {
				text = "The dry run for " + req.Site + " succeeded; no certificate was saved."
			}
			return certsDoneMsg{text: text, err: err}
		},
	})
}

// renew renews the selected certificate, or all of them.
func (v *Certs) renew(all bool) tea.Cmd {
	if err := v.certbotMissing(); err != nil {
		return ui.Err(err)
	}
	name, title := "", "Renewing all certificates"
	if !all {
		c := v.selected()
		if c == nil || c.External {
			return ui.Status("Select a certbot certificate to renew.")
		}
		name, title = c.Name, "Renewing "+c.Name
	}
	a := v.ctx.App
	return ui.Msg(ui.TaskMsg{
		Title: title,
		Run:   func(ctx context.Context, sink progress.Sink) error { return a.Certs.Renew(ctx, name, false, sink) },
		Done:  func(err error) tea.Msg { return certsDoneMsg{text: "Renewal finished.", err: err} },
	})
}

// remove confirms and deletes the selected certificate.
func (v *Certs) remove() tea.Cmd {
	c := v.selected()
	if c == nil || c.External {
		return ui.Status("Select a certbot certificate to delete.")
	}
	name, a := c.Name, v.ctx.App
	question := fmt.Sprintf("Delete certificate %s?", name)
	if len(c.Sites) > 0 {
		question = fmt.Sprintf("Delete certificate %s (used by %s)?", name, strings.Join(c.Sites, ", "))
	}
	return ui.Msg(ui.ConfirmMsg{
		Question: question,
		OnYes: func() tea.Cmd {
			return ui.Msg(ui.TaskMsg{
				Title: "Deleting " + name,
				Run:   func(ctx context.Context, sink progress.Sink) error { return a.Certs.Delete(ctx, name, sink) },
				Done:  func(err error) tea.Msg { return certsDoneMsg{text: "Deleted certificate " + name + ".", err: err} },
			})
		},
	})
}

// Render implements ui.View.
func (v *Certs) Render(width, height int) string {
	t := v.ctx.Theme
	if v.form != nil {
		return strings.Join(v.form.View(t, width), "\n")
	}
	lines := []string{t.Title.Render("Certificates")}
	if v.status != nil {
		switch {
		case !v.status.Installed:
			lines = append(lines, t.Warn.Render("certbot is not installed.")+" "+t.Muted.Render(ui.Truncate(v.status.InstallHint, width-26)))
		default:
			timer := t.Warn.Render("no renewal timer found")
			if tm := v.status.Timer; tm != nil && tm.Found {
				state := "inactive"
				style := t.Warn
				if tm.Active {
					state, style = "active", t.OK
				}
				timer = fmt.Sprintf("%s %s (%s)", tm.Kind, tm.Unit, style.Render(state))
			}
			lines = append(lines, t.Muted.Render("certbot installed · renewal: ")+timer)
		}
	}
	lines = append(lines, "")
	switch {
	case v.loading && v.certs == nil:
		lines = append(lines, t.Muted.Render("Loading..."))
	case v.err != nil:
		lines = append(lines, t.Error.Render(ui.Truncate("Could not load the certificates: "+v.err.Error(), width)))
	case len(v.certs) == 0:
		lines = append(lines, t.Muted.Render("No certificates yet. Press i to issue one for a site."))
	default:
		lines = append(lines, v.grid.View(t, width, height-len(lines))...)
	}
	return strings.Join(lines, "\n")
}

// Keys implements ui.View.
func (v *Certs) Keys() []key.Binding {
	k := certsKeys
	if v.form != nil {
		return nil
	}
	return []key.Binding{k.Issue, k.Install, k.Renew, k.RenewAll, k.Delete, k.Refresh}
}

// Commands implements ui.View.
func (v *Certs) Commands() []ui.Command {
	return []ui.Command{
		{Title: "Certs: issue a certificate", Run: v.openIssue},
		{Title: "Certs: install a certificate into a site", Run: v.openInstall},
		{Title: "Certs: renew selected", Run: func() tea.Cmd { return v.renew(false) }},
		{Title: "Certs: renew all", Run: func() tea.Cmd { return v.renew(true) }},
		{Title: "Certs: delete selected", Run: v.remove},
		{Title: "Certs: refresh", Run: v.reload},
	}
}

// Capturing implements ui.View.
func (v *Certs) Capturing() bool { return v.form != nil }

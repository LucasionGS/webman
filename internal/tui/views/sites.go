package views

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
	"github.com/LucasionGS/webman/internal/webserver"
)

var sitesKeys = struct {
	Up, Down, PageUp, PageDown, Open, Enable, Disable, Edit, Remove, Reload, New, Filter, Refresh, Back key.Binding
}{
	Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	PageUp:   key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "page up")),
	PageDown: key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "page down")),
	Open:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "details")),
	Enable:   key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "enable")),
	Disable:  key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "disable")),
	Edit:     key.NewBinding(key.WithKeys("E"), key.WithHelp("E", "edit")),
	Remove:   key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "remove")),
	Reload:   key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "reload nginx")),
	New:      key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new")),
	Filter:   key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
	Refresh:  key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
	Back:     key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),
}

// Messages of the Sites view.
type (
	sitesLoadedMsg struct {
		sites []app.SiteSummary
		err   error
	}
	siteDetailMsg struct {
		name    string
		content []byte
		err     error
	}
	siteChangedMsg struct { // enable or disable finished
		name string
		past string
		res  *priv.Result
		err  error
	}
	siteEditedMsg struct { // the editor closed
		name   string
		edited []byte
	}
	siteSavedMsg struct { // the edited config was written and validated
		name   string
		edited []byte
		res    *priv.Result
		err    error
	}
	siteRemovedMsg struct {
		name string
		res  *app.RemoveSiteResult
		err  error
	}
)

// siteDetail is the details page of one site.
type siteDetail struct {
	site    app.SiteSummary
	config  []string
	loading bool
	scroll  int
}

// Sites is the Sites view: a filterable table with enable/disable, edit, remove, details and nginx reload.
type Sites struct {
	ctx ui.Context

	sites   []app.SiteSummary
	shown   []int // indexes into sites that match the filter
	cursor  int
	offset  int
	loading bool
	err     error

	filter    *ui.Input
	filtering bool
	query     string

	detail *siteDetail
}

var _ ui.View = (*Sites)(nil)

// NewSites creates the Sites view.
func NewSites(ctx ui.Context) *Sites {
	return &Sites{ctx: ctx, filter: ui.NewInput("", 30)}
}

// ID implements ui.View.
func (v *Sites) ID() string { return "sites" }

// Title implements ui.View.
func (v *Sites) Title() string { return "Sites" }

// Init implements ui.View.
func (v *Sites) Init() tea.Cmd {
	v.detail = nil
	return v.reload()
}

// reload fetches the sites with their certificate state.
func (v *Sites) reload() tea.Cmd {
	v.loading = true
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			var sites []app.SiteSummary
			err := ui.Guard(func() (err error) {
				sites, err = a.ListSites(ctx, true)
				return err
			})
			if err != nil {
				// Certificate lookups must not take the table down.
				var plain []app.SiteSummary
				if perr := ui.Guard(func() (err error) {
					plain, err = a.ListSites(ctx, false)
					return err
				}); perr == nil {
					sites, err = plain, nil
				}
			}
			return sitesLoadedMsg{sites: sites, err: err}
		}
	})
}

// selected returns the site under the cursor, or nil.
func (v *Sites) selected() *app.SiteSummary {
	if v.detail != nil {
		return &v.detail.site
	}
	if v.cursor < 0 || v.cursor >= len(v.shown) || v.shown[v.cursor] >= len(v.sites) {
		return nil
	}
	return &v.sites[v.shown[v.cursor]]
}

// applyFilter recomputes the visible rows and keeps the cursor on the same site when possible.
func (v *Sites) applyFilter() {
	v.applyFilterKeeping("")
}

// applyFilterKeeping recomputes the visible rows and puts the cursor on the site called keep, else on the row it was on.
func (v *Sites) applyFilterKeeping(keep string) {
	if keep == "" {
		if s := v.selected(); s != nil {
			keep = s.Name
		}
	}
	oldCursor := v.cursor
	words := strings.Fields(strings.ToLower(v.query))
	v.shown = v.shown[:0]
	for i, s := range v.sites {
		hay := strings.ToLower(s.Name + " " + strings.Join(s.Domains(), " ") + " " + siteTarget(&s.Site))
		match := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				match = false
				break
			}
		}
		if match {
			v.shown = append(v.shown, i)
		}
	}
	v.cursor = max(0, min(oldCursor, len(v.shown)-1))
	for i, idx := range v.shown {
		if v.sites[idx].Name == keep {
			v.cursor = i
		}
	}
}

// Update implements ui.View.
func (v *Sites) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.reload()
	case sitesLoadedMsg:
		v.loading = false
		v.err = msg.err
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		keep := ""
		if s := v.selected(); s != nil {
			keep = s.Name
		}
		v.sites = msg.sites
		v.applyFilterKeeping(keep)
	case siteDetailMsg:
		if v.detail == nil || v.detail.site.Name != msg.name {
			return v, nil
		}
		v.detail.loading = false
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.detail.config = strings.Split(strings.TrimRight(string(msg.content), "\n"), "\n")
	case siteChangedMsg:
		if msg.err != nil {
			return v, tea.Batch(ui.Err(msg.err), v.reload())
		}
		return v, tea.Batch(v.txStatus(fmt.Sprintf("%s site %s.", msg.past, msg.name), msg.res), v.reload())
	case siteEditedMsg:
		if string(msg.edited) == "" {
			return v, ui.Err(apperr.Failed("The edited config of %s is empty, so it was not saved.", msg.name))
		}
		return v, v.save(msg.name, msg.edited)
	case siteSavedMsg:
		return v, v.saved(msg)
	case siteRemovedMsg:
		if msg.err != nil {
			return v, tea.Batch(ui.Err(msg.err), v.reload())
		}
		v.detail = nil
		text := fmt.Sprintf("Removed site %s.", msg.name)
		if len(msg.res.Warnings) > 0 {
			text += " Warning: " + strings.Join(msg.res.Warnings, " ")
		}
		return v, tea.Batch(v.txStatus(text, msg.res.Change), v.reload())
	case tea.KeyPressMsg:
		if v.filtering {
			return v, v.filterKey(msg)
		}
		if v.detail != nil {
			return v, v.detailKey(msg)
		}
		return v, v.listKey(msg)
	case tea.PasteMsg:
		if v.filtering {
			v.filter.Update(msg)
			v.query = v.filter.Value()
			v.applyFilter()
		}
	}
	return v, nil
}

// txStatus reports a finished change, with a warning when nginx did not reload.
func (v *Sites) txStatus(text string, res *priv.Result) tea.Cmd {
	if res == nil {
		return ui.Status(text)
	}
	if res.PostFailed {
		return ui.Msg(ui.StatusMsg{Text: text + " nginx did not reload; check it with the nginx test.", Error: true})
	}
	if res.HistoryID != "" {
		text += " Undo from History (" + res.HistoryID + ")."
	}
	return ui.Status(text)
}

// filterKey handles typing in the filter box.
func (v *Sites) filterKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		v.filtering = false
	case "esc":
		v.filtering = false
		v.filter.SetValue("")
		v.query = ""
		v.applyFilter()
	case "up":
		v.move(-1)
	case "down":
		v.move(1)
	default:
		if v.filter.Update(msg) {
			v.query = v.filter.Value()
			v.applyFilter()
		}
	}
	return nil
}

// move moves the cursor by delta rows.
func (v *Sites) move(delta int) {
	v.cursor = max(0, min(len(v.shown)-1, v.cursor+delta))
}

// listKey handles keys on the table.
func (v *Sites) listKey(msg tea.KeyPressMsg) tea.Cmd {
	k := sitesKeys
	switch {
	case key.Matches(msg, k.Up):
		v.move(-1)
	case key.Matches(msg, k.Down):
		v.move(1)
	case key.Matches(msg, k.PageUp):
		v.move(-10)
	case key.Matches(msg, k.PageDown):
		v.move(10)
	case key.Matches(msg, k.Open):
		return v.open()
	case key.Matches(msg, k.Enable):
		return v.toggle(true)
	case key.Matches(msg, k.Disable):
		return v.toggle(false)
	case key.Matches(msg, k.Edit):
		return v.edit()
	case key.Matches(msg, k.Remove):
		return v.remove()
	case key.Matches(msg, k.Reload):
		return ui.NginxControl(v.ctx, webserver.ActionReload)
	case key.Matches(msg, k.New):
		return v.newSite()
	case key.Matches(msg, k.Filter):
		v.filtering = true
	case key.Matches(msg, k.Refresh):
		return v.reload()
	case msg.String() == "esc" && v.query != "":
		v.filter.SetValue("")
		v.query = ""
		v.applyFilter()
	}
	return nil
}

// detailKey handles keys on the details page.
func (v *Sites) detailKey(msg tea.KeyPressMsg) tea.Cmd {
	k := sitesKeys
	switch {
	case key.Matches(msg, k.Back):
		v.detail = nil
	case key.Matches(msg, k.Up):
		v.detail.scroll = max(0, v.detail.scroll-1)
	case key.Matches(msg, k.Down):
		v.detail.scroll++
	case key.Matches(msg, k.PageUp):
		v.detail.scroll = max(0, v.detail.scroll-10)
	case key.Matches(msg, k.PageDown):
		v.detail.scroll += 10
	case key.Matches(msg, k.Enable):
		return v.toggle(true)
	case key.Matches(msg, k.Disable):
		return v.toggle(false)
	case key.Matches(msg, k.Edit):
		return v.edit()
	case key.Matches(msg, k.Remove):
		return v.remove()
	case key.Matches(msg, k.Reload):
		return ui.NginxControl(v.ctx, webserver.ActionReload)
	}
	return nil
}

// open shows the details page of the selected site and loads its config file.
func (v *Sites) open() tea.Cmd {
	s := v.selected()
	if s == nil {
		return nil
	}
	v.detail = &siteDetail{site: *s, loading: true}
	name := s.Name
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			content, err := a.Web.ReadSite(ctx, name)
			return siteDetailMsg{name: name, content: content, err: err}
		}
	})
}

// toggle enables or disables the selected site.
func (v *Sites) toggle(enable bool) tea.Cmd {
	s := v.selected()
	if s == nil {
		return nil
	}
	name, a := s.Name, v.ctx.App
	if s.Enabled == enable {
		return ui.Status(fmt.Sprintf("Site %s is already %s.", name, map[bool]string{true: "enabled", false: "disabled"}[enable]))
	}
	doing, past, apply := "Disabling", "Disabled", a.Web.DisableSite
	if enable {
		doing, past, apply = "Enabling", "Enabled", a.Web.EnableSite
	}
	var res *priv.Result
	return ui.Msg(ui.TaskMsg{
		Title: fmt.Sprintf("%s site %s", doing, name),
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step(fmt.Sprintf("%s site %s...", doing, name))
			res, err = apply(ctx, name)
			return err
		},
		Done: func(err error) tea.Msg { return siteChangedMsg{name: name, past: past, res: res, err: err} },
	})
}

// edit reads the selected site's config and opens the editor on it.
func (v *Sites) edit() tea.Cmd {
	s := v.selected()
	if s == nil {
		return nil
	}
	name := s.Name
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			content, err := a.Web.ReadSite(ctx, name)
			if err != nil {
				return ui.ErrMsg{Err: err}
			}
			return editMsg(name, content)
		}
	})
}

// editMsg builds the root message that opens the editor and reports back as siteEditedMsg.
func editMsg(name string, content []byte) ui.EditMsg {
	return ui.EditMsg{
		Name:    name + ".conf",
		Content: content,
		OnDone: func(edited []byte, changed bool, err error) tea.Msg {
			if !changed {
				return ui.StatusMsg{Text: fmt.Sprintf("No changes made to %s.", name)}
			}
			return siteEditedMsg{name: name, edited: edited}
		},
	}
}

// save writes the edited config through the same service the CLI uses (validated, rolled back on error).
func (v *Sites) save(name string, edited []byte) tea.Cmd {
	a := v.ctx.App
	var res *priv.Result
	return ui.Msg(ui.TaskMsg{
		Title: "Saving site " + name,
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step(fmt.Sprintf("Validating and saving %s...", name))
			res, err = a.Web.WriteSite(ctx, name, edited)
			return err
		},
		Done: func(err error) tea.Msg { return siteSavedMsg{name: name, edited: edited, res: res, err: err} },
	})
}

// saved handles the outcome of a save: on a validation failure it shows nginx's error and offers to edit again.
func (v *Sites) saved(msg siteSavedMsg) tea.Cmd {
	if msg.err == nil {
		return tea.Batch(v.txStatus(fmt.Sprintf("Saved site %s.", msg.name), msg.res), v.reload())
	}
	ae := apperr.As(msg.err)
	if ae == nil || ae.Code != apperr.Validation {
		return ui.Err(msg.err)
	}
	return ui.Msg(ui.ConfirmMsg{
		Question: ae.Message + " The previous config was restored. Edit again?",
		Detail:   ae.Detail,
		OnYes:    func() tea.Cmd { return ui.Msg(editMsg(msg.name, msg.edited)) },
	})
}

// remove asks the same questions as `webman site remove`: the site, then its web root and certificate.
func (v *Sites) remove() tea.Cmd {
	s := v.selected()
	if s == nil {
		return nil
	}
	site := s.Site
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Delete site %s (%s)?", site.Name, site.File),
		OnYes:    func() tea.Cmd { return v.askRoot(site) },
	})
}

func (v *Sites) askRoot(site webserver.Site) tea.Cmd {
	if site.Root == "" {
		return v.askCert(site, false)
	}
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Also delete the web root of %s?", site.Name),
		Detail:   site.Root,
		OnYes:    func() tea.Cmd { return v.askCert(site, true) },
		OnNo:     func() tea.Cmd { return v.askCert(site, false) },
	})
}

func (v *Sites) askCert(site webserver.Site, removeRoot bool) tea.Cmd {
	if site.SSLCertificate == "" {
		return v.doRemove(site, removeRoot, false)
	}
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Also delete the certificate of %s?", site.Name),
		Detail:   site.SSLCertificate,
		OnYes:    func() tea.Cmd { return v.doRemove(site, removeRoot, true) },
		OnNo:     func() tea.Cmd { return v.doRemove(site, removeRoot, false) },
	})
}

func (v *Sites) doRemove(site webserver.Site, removeRoot, removeCert bool) tea.Cmd {
	a := v.ctx.App
	var res *app.RemoveSiteResult
	return ui.Msg(ui.TaskMsg{
		Title: "Removing site " + site.Name,
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			res, err = a.RemoveSite(ctx, app.RemoveSiteRequest{Site: site.Name, RemoveRoot: removeRoot, RemoveCert: removeCert}, sink)
			return err
		},
		Done: func(err error) tea.Msg { return siteRemovedMsg{name: site.Name, res: res, err: err} },
	})
}

// newSite explains that creation arrives with templates.
func (v *Sites) newSite() tea.Cmd {
	return ui.Msg(ui.InfoMsg{
		Title: "New site",
		Text:  "Creating a site from a template arrives in the next milestone (Templates). Until then you can enable, disable, edit and remove the sites listed here.",
	})
}

// Render implements ui.View.
func (v *Sites) Render(width, height int) string {
	if v.detail != nil {
		return v.renderDetail(width, height)
	}
	t := v.ctx.Theme
	switch {
	case v.loading && len(v.sites) == 0:
		return t.Muted.Render("Loading sites...")
	case v.err != nil && len(v.sites) == 0:
		return t.Error.Render(ui.Truncate("Could not load the sites: "+v.err.Error(), width))
	case len(v.sites) == 0:
		return t.Muted.Render("No sites found. Press n to create one.")
	}

	var lines []string
	if v.filtering || v.query != "" {
		label := t.Accent.Render("filter ")
		if v.filtering {
			v.filter.Width = max(10, width-8)
			lines = append(lines, label+v.filter.View(t))
		} else {
			lines = append(lines, label+v.query+t.Muted.Render("  (esc clears)"))
		}
	}

	// Column widths: name and the fixed columns first, domains and target share the rest.
	nameW := 4
	for _, i := range v.shown {
		nameW = max(nameW, len([]rune(v.sites[i].Name)))
	}
	nameW = min(nameW, max(12, width/4))
	const enabledW, sslW = 8, 9
	flex := max(10, width-nameW-enabledW-sslW-8)
	domainsW := flex * 2 / 5
	targetW := flex - domainsW
	cols := func(name, enabled, domains, target, ssl string) string {
		return ui.PadRight(name, nameW) + "  " + ui.PadRight(enabled, enabledW) + "  " + ui.PadRight(domains, domainsW) + "  " +
			ui.PadRight(target, targetW) + "  " + ui.PadRight(ssl, sslW)
	}
	lines = append(lines, t.Header.Render(ui.PadRight(cols("NAME", "ENABLED", "DOMAINS", "ROOT/TARGET", "SSL"), width)))

	rowsH := max(1, height-len(lines)-1)
	v.offset = ui.KeepVisible(v.offset, v.cursor, rowsH)
	v.offset = max(0, min(v.offset, len(v.shown)-rowsH))
	for i := v.offset; i < min(len(v.shown), v.offset+rowsH); i++ {
		s := v.sites[v.shown[i]]
		enabled := "○ no"
		if s.Enabled {
			enabled = "● yes"
		}
		domains := strings.Join(s.Domains(), ",")
		if domains == "" {
			domains = "-"
		}
		row := ui.PadRight(cols(s.Name, enabled, domains, siteTarget(&s.Site), siteSSL(&s)), width)
		switch {
		case i == v.cursor:
			row = t.Selected.Render(row)
		case !s.Enabled:
			row = t.Muted.Render(row)
		}
		lines = append(lines, row)
	}
	if len(v.shown) == 0 {
		lines = append(lines, t.Muted.Render("No sites match the filter."))
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, t.Muted.Render(fmt.Sprintf("%d of %d sites", len(v.shown), len(v.sites))))
	return strings.Join(lines, "\n")
}

// renderDetail draws the details page: the key facts, then the config file.
func (v *Sites) renderDetail(width, height int) string {
	t := v.ctx.Theme
	s := &v.detail.site
	orDash := func(x string) string {
		if x == "" {
			return "-"
		}
		return x
	}
	logs := func(refs []webserver.LogRef) string {
		if len(refs) == 0 {
			return "(server default)"
		}
		paths := make([]string, len(refs))
		for i, r := range refs {
			paths[i] = r.Path
		}
		return strings.Join(paths, ", ")
	}
	pairs := [][2]string{
		{"File", s.File},
		{"Enabled", ui.YesNo(s.Enabled)},
		{"Server names", orDash(strings.Join(s.ServerNames, " "))},
		{"Listen", orDash(strings.Join(s.Listen, ", "))},
		{"Root", orDash(s.Root)},
		{"SSL", siteSSL(s)},
	}
	if s.SSLCertificate != "" {
		pairs = append(pairs, [2]string{"Certificate", s.SSLCertificate})
	}
	pairs = append(pairs, [2]string{"Access log", logs(s.AccessLogs)}, [2]string{"Error log", logs(s.ErrorLogs)})
	if len(s.ProxyPass) > 0 {
		pairs = append(pairs, [2]string{"Proxy", strings.Join(s.ProxyPass, ", ")})
	}
	if s.PHP {
		pairs = append(pairs, [2]string{"PHP", "yes"})
	}
	if s.Template != "" {
		pairs = append(pairs, [2]string{"Template", s.Template})
	}

	lines := []string{t.Title.Render(s.Name)}
	for _, p := range pairs {
		lines = append(lines, ui.Truncate(t.Muted.Render(ui.PadRight(p[0], 13))+p[1], width))
	}
	lines = append(lines, "", t.Header.Render("Config"))
	head := len(lines)

	var body []string
	if v.detail.loading {
		body = []string{t.Muted.Render("Loading config...")}
	}
	for _, l := range v.detail.config {
		body = append(body, ui.Truncate(strings.ReplaceAll(l, "\t", "    "), width))
	}
	room := max(1, height-head)
	shown, off := ui.Window(body, v.detail.scroll, room)
	v.detail.scroll = off
	return strings.Join(append(lines, shown...), "\n")
}

// siteTarget summarises what a site serves: its root, proxy upstream or "-".
func siteTarget(s *webserver.Site) string {
	switch {
	case len(s.ProxyPass) > 0:
		return "proxy " + strings.Join(s.ProxyPass, ",")
	case s.Root != "":
		return s.Root
	}
	return "-"
}

// siteSSL formats the SSL column: "no", "yes", or "yes 45d" with the certificate's days left.
func siteSSL(s *app.SiteSummary) string {
	if !s.SSL {
		return "no"
	}
	if s.Cert != nil {
		switch {
		case s.Cert.Cert != nil && s.Cert.Cert.DaysLeft < 0:
			return "expired"
		case s.Cert.Cert != nil:
			return fmt.Sprintf("yes %dd", s.Cert.Cert.DaysLeft)
		case s.Cert.External:
			return "yes ext"
		}
	}
	return "yes"
}

// Keys implements ui.View.
func (v *Sites) Keys() []key.Binding {
	k := sitesKeys
	if v.detail != nil {
		return []key.Binding{k.Back, k.Enable, k.Disable, k.Edit, k.Remove, k.Reload}
	}
	return []key.Binding{k.Open, k.Enable, k.Disable, k.Edit, k.Remove, k.Reload, k.New, k.Filter}
}

// Commands implements ui.View.
func (v *Sites) Commands() []ui.Command {
	return []ui.Command{
		{Title: "Sites: enable selected", Run: func() tea.Cmd { return v.toggle(true) }},
		{Title: "Sites: disable selected", Run: func() tea.Cmd { return v.toggle(false) }},
		{Title: "Sites: edit selected in the editor", Run: v.edit},
		{Title: "Sites: remove selected", Run: v.remove},
		{Title: "Sites: show details of selected", Run: v.open},
		{Title: "Sites: filter", Run: func() tea.Cmd {
			v.filtering = true
			return nil
		}},
		{Title: "Sites: new (from a template)", Run: v.newSite},
		{Title: "Sites: refresh", Run: v.reload},
	}
}

// Capturing implements ui.View.
func (v *Sites) Capturing() bool { return v.filtering }

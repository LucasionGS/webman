package views

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/templates"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

var templatesKeys = struct {
	Up, Down, Open, Back, New, Sources, Add, Remove, Update, Refresh key.Binding
}{
	Up:      key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:    key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	Open:    key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "details")),
	Back:    key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),
	New:     key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new site")),
	Sources: key.NewBinding(key.WithKeys("S"), key.WithHelp("S", "sources")),
	Add:     key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add source")),
	Remove:  key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "remove")),
	Update:  key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "update")),
	Refresh: key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
}

// Messages of the Templates view.
type (
	templatesLoadedMsg struct {
		list    []templates.Listing
		sources []templates.SourceInfo
		err     error
	}
	sourceDoneMsg struct {
		text string
		err  error
	}
)

type templatesPage int

const (
	pageList templatesPage = iota
	pageDetail
	pageSources
)

// Templates is the Templates view: the templates with availability, a details page, source management, and the new-site flow.
type Templates struct {
	ctx ui.Context

	list    []templates.Listing
	sources []templates.SourceInfo
	grid    *ui.Grid
	srcGrid *ui.Grid
	page    templatesPage
	scroll  int
	loading bool
	form    *ui.Form // the add-source form

	flow    *newSiteFlow // non-nil while the new-site flow runs
	wantNew bool         // open the flow as soon as the list is loaded (jump from Sites)
}

var _ ui.View = (*Templates)(nil)

// NewTemplates creates the Templates view.
func NewTemplates(ctx ui.Context) *Templates {
	v := &Templates{ctx: ctx}
	v.grid = ui.NewGrid(
		ui.GridCol{Title: "TEMPLATE", Min: 10, Max: 24},
		ui.GridCol{Title: "SOURCE", Min: 7, Max: 16},
		ui.GridCol{Title: "STATUS", Min: 8, Max: 24},
		ui.GridCol{Title: "DESCRIPTION", Min: 10, Flex: 1},
	)
	v.grid.Tone = func(row, col int) ui.Tone {
		if row >= len(v.list) {
			return ui.ToneNormal
		}
		l := v.list[row]
		switch {
		case col == 2 && l.Availability.Status == templates.Available:
			return ui.ToneOK
		case col == 2 && l.Availability.Status == templates.VhostOnly:
			return ui.ToneWarn
		case col == 2:
			return ui.ToneError
		case l.Shadowed:
			return ui.ToneMuted
		}
		return ui.ToneNormal
	}
	v.srcGrid = ui.NewGrid(
		ui.GridCol{Title: "SOURCE", Min: 7, Max: 18},
		ui.GridCol{Title: "KIND", Min: 6},
		ui.GridCol{Title: "TEMPLATES", Min: 9, Right: true},
		ui.GridCol{Title: "LOCATION", Min: 10, Flex: 1},
	)
	v.srcGrid.Tone = func(row, col int) ui.Tone {
		if row < len(v.sources) && v.sources[row].Error != "" {
			return ui.ToneWarn
		}
		return ui.ToneNormal
	}
	return v
}

// ID implements ui.View.
func (v *Templates) ID() string { return "templates" }

// Title implements ui.View.
func (v *Templates) Title() string { return "Templates" }

// Init implements ui.View.
func (v *Templates) Init() tea.Cmd {
	v.form, v.flow, v.wantNew = nil, nil, false
	if v.page == pageDetail {
		v.page = pageList
	}
	return v.reload()
}

// reload lists the templates and sources. A source that cannot be read only produces a warning in the sources page.
func (v *Templates) reload() tea.Cmd {
	v.loading = true
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			out := templatesLoadedMsg{}
			out.err = ui.Guard(func() (err error) {
				out.list, err = a.Templates.List(ctx)
				return err
			})
			_ = ui.Guard(func() (err error) {
				out.sources, err = a.Templates.Sources(ctx)
				return err
			})
			return out
		}
	})
}

// selected returns the template under the cursor, or nil.
func (v *Templates) selected() *templates.Listing {
	if v.grid.Cursor >= len(v.list) {
		return nil
	}
	return &v.list[v.grid.Cursor]
}

// Update implements ui.View.
func (v *Templates) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.reload()
	case ui.SwitchViewMsg:
		if msg.Arg == "new" {
			v.wantNew = true
		}
	case templatesLoadedMsg:
		v.loading = false
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.list, v.sources = msg.list, msg.sources
		rows := make([][]string, len(v.list))
		for i, l := range v.list {
			src := l.Template.Source
			if l.Shadowed {
				src += " (shadowed)"
			}
			rows[i] = []string{l.Template.Name, src, availabilityText(l.Availability), l.Template.Description}
		}
		v.grid.SetRows(rows)
		srows := make([][]string, len(v.sources))
		for i, s := range v.sources {
			where := s.URL
			if where == "" {
				where = s.Path
			}
			if s.Error != "" {
				where = "! " + s.Error
			}
			srows[i] = []string{s.Name, s.Kind, fmt.Sprint(s.Templates), where}
		}
		v.srcGrid.SetRows(srows)
		if v.wantNew {
			v.wantNew = false
			return v, v.startFlow()
		}
	case sourceDoneMsg:
		if msg.err != nil {
			return v, tea.Batch(ui.Err(msg.err), v.reload())
		}
		return v, tea.Batch(ui.Status(msg.text), v.reload())
	case tea.PasteMsg:
		switch {
		case v.flow != nil:
			return v, v.flow.update(v, msg)
		case v.form != nil:
			v.form.Update(msg)
		}
	case tea.KeyPressMsg:
		switch {
		case v.flow != nil:
			return v, v.flow.update(v, msg)
		case v.form != nil:
			return v, v.formKey(msg)
		}
		return v, v.listKey(msg)
	default:
		if v.flow != nil {
			return v, v.flow.update(v, msg)
		}
	}
	return v, nil
}

// availabilityText summarises the status with the missing dependencies.
func availabilityText(a templates.Availability) string {
	switch a.Status {
	case templates.VhostOnly:
		return "vhost only (needs " + strings.Join(a.MissingInit, ", ") + ")"
	case templates.Unavailable:
		return "unavailable (needs " + strings.Join(a.MissingVhost, ", ") + ")"
	}
	return "available"
}

func (v *Templates) listKey(msg tea.KeyPressMsg) tea.Cmd {
	k := templatesKeys
	grid := v.grid
	if v.page == pageSources {
		grid = v.srcGrid
	}
	switch {
	case v.page == pageDetail:
		switch {
		case key.Matches(msg, k.Back):
			v.page = pageList
		case key.Matches(msg, k.Up):
			v.scroll = max(0, v.scroll-1)
		case key.Matches(msg, k.Down):
			v.scroll++
		case key.Matches(msg, k.New):
			return v.startFlow()
		}
		return nil
	case key.Matches(msg, k.Up):
		grid.Move(-1)
	case key.Matches(msg, k.Down):
		grid.Move(1)
	case key.Matches(msg, k.Back):
		v.page = pageList
	case key.Matches(msg, k.Open):
		if v.page == pageList && v.selected() != nil {
			v.page, v.scroll = pageDetail, 0
		}
	case key.Matches(msg, k.New):
		return v.startFlow()
	case key.Matches(msg, k.Sources):
		v.page = pageSources
	case key.Matches(msg, k.Add):
		if v.page == pageSources {
			v.openAdd()
		}
	case key.Matches(msg, k.Remove):
		if v.page == pageSources {
			return v.removeSource()
		}
	case key.Matches(msg, k.Update):
		if v.page == pageSources {
			return v.updateSources()
		}
	case key.Matches(msg, k.Refresh):
		return v.reload()
	}
	return nil
}

// openAdd shows the add-source form.
func (v *Templates) openAdd() {
	name := ui.Text("name", "Name", "", "lowercase letters, digits and dashes")
	name.Required = true
	loc := ui.Text("location", "URL/path", "", "git clone URL, or a directory for kind dir")
	loc.Required = true
	v.form = ui.NewForm("Add a template source",
		name,
		ui.Choice("kind", "Kind", []string{"git", "dir"}, "git"),
		loc,
		ui.Text("ref", "Ref", "", "git branch or tag (empty = the default branch)"),
	)
}

func (v *Templates) formKey(msg tea.KeyPressMsg) tea.Cmd {
	submit, cancel := v.form.Update(msg)
	switch {
	case cancel:
		v.form = nil
	case submit:
		if p := v.form.Validate(); p != "" {
			v.form.Err = p
			return nil
		}
		src := config.TemplateSource{Name: v.form.Value("name"), Type: v.form.Value("kind")}
		if src.Type == "git" {
			src.URL, src.Ref = v.form.Value("location"), v.form.Value("ref")
		} else {
			src.Path = v.form.Value("location")
		}
		v.form = nil
		a := v.ctx.App
		return ui.Msg(ui.TaskMsg{
			Title: "Adding the source " + src.Name,
			Run:   func(ctx context.Context, sink progress.Sink) error { return a.Templates.AddSource(ctx, src, sink) },
			Done: func(err error) tea.Msg {
				return sourceDoneMsg{text: "Added the template source " + src.Name + ".", err: err}
			},
		})
	}
	return nil
}

func (v *Templates) removeSource() tea.Cmd {
	if v.srcGrid.Cursor >= len(v.sources) {
		return nil
	}
	name, a := v.sources[v.srcGrid.Cursor].Name, v.ctx.App
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Remove the template source %s and its clone?", name),
		OnYes: func() tea.Cmd {
			return func() tea.Msg {
				err := a.Templates.RemoveSource(v.ctx.Ctx, name)
				return sourceDoneMsg{text: "Removed the template source " + name + ".", err: err}
			}
		},
	})
}

func (v *Templates) updateSources() tea.Cmd {
	a := v.ctx.App
	return ui.Msg(ui.TaskMsg{
		Title: "Updating the template sources",
		Run:   func(ctx context.Context, sink progress.Sink) error { return a.Templates.UpdateSources(ctx, nil, sink) },
		Done:  func(err error) tea.Msg { return sourceDoneMsg{text: "Template sources are up to date.", err: err} },
	})
}

// Render implements ui.View.
func (v *Templates) Render(width, height int) string {
	t := v.ctx.Theme
	switch {
	case v.flow != nil:
		return v.flow.render(v, width, height)
	case v.form != nil:
		return strings.Join(v.form.View(t, width), "\n")
	case v.page == pageDetail:
		return v.renderDetail(width, height)
	case v.page == pageSources:
		lines := []string{t.Title.Render("Template sources") + t.Muted.Render("  resolution order: local, these sources, built-in"), ""}
		if len(v.sources) == 0 {
			return strings.Join(append(lines, t.Muted.Render("No sources.")), "\n")
		}
		return strings.Join(append(lines, v.srcGrid.View(t, width, height-len(lines))...), "\n")
	}
	lines := []string{t.Title.Render("Templates") + t.Muted.Render("  enter shows the manifest, n creates a site"), ""}
	switch {
	case v.loading && len(v.list) == 0:
		lines = append(lines, t.Muted.Render("Loading..."))
	case len(v.list) == 0:
		lines = append(lines, t.Muted.Render("No templates found. Add a source with S, then a."))
	default:
		lines = append(lines, v.grid.View(t, width, height-len(lines))...)
	}
	return strings.Join(lines, "\n")
}

// renderDetail shows the manifest of the selected template.
func (v *Templates) renderDetail(width, height int) string {
	t := v.ctx.Theme
	l := v.selected()
	if l == nil {
		return ""
	}
	tpl := l.Template
	lines := []string{t.Title.Render(tpl.Ref), ""}
	lines = append(lines, ui.Wrap(tpl.Description, width)...)
	lines = append(lines, "", t.Muted.Render("Status: ")+availabilityText(l.Availability))
	for _, h := range l.Availability.Hints {
		lines = append(lines, "  "+t.Muted.Render("install: "+h))
	}
	if len(tpl.Requires.Vhost)+len(tpl.Requires.Init) > 0 {
		lines = append(lines, "", t.Header.Render("Requires"))
		if len(tpl.Requires.Vhost) > 0 {
			lines = append(lines, "  vhost: "+strings.Join(tpl.Requires.Vhost, ", "))
		}
		if len(tpl.Requires.Init) > 0 {
			lines = append(lines, "  init:  "+strings.Join(tpl.Requires.Init, ", "))
		}
	}
	if len(tpl.Variables) > 0 {
		lines = append(lines, "", t.Header.Render("Variables"))
		for _, vr := range tpl.Variables {
			extra := ""
			switch {
			case len(vr.Choices) > 0:
				extra = " choices: " + strings.Join(vr.Choices, ", ")
			case vr.Default != "":
				extra = " default: " + vr.Default
			}
			if vr.Required {
				extra += " (required)"
			}
			lines = append(lines, ui.Truncate("  "+t.Accent.Render(vr.Name)+t.Muted.Render(extra), width))
		}
	}
	if len(tpl.Init) > 0 {
		lines = append(lines, "", t.Header.Render("Init steps (--init)"))
		for _, st := range tpl.Init {
			name := st.Name
			if name == "" {
				name = st.Run
			}
			lines = append(lines, ui.Truncate("  "+name, width))
		}
	}
	if tpl.Database != nil {
		lines = append(lines, "", t.Header.Render("Database"), "  provisions a database and user with --init")
	}
	shown, off := ui.Window(lines, v.scroll, height)
	v.scroll = off
	return strings.Join(shown, "\n")
}

// Keys implements ui.View.
func (v *Templates) Keys() []key.Binding {
	k := templatesKeys
	switch {
	case v.flow != nil:
		return v.flow.keys()
	case v.form != nil:
		return nil
	case v.page == pageDetail:
		return []key.Binding{k.Back, k.New, k.Up, k.Down}
	case v.page == pageSources:
		return []key.Binding{k.Back, k.Add, k.Remove, k.Update}
	}
	return []key.Binding{k.Open, k.New, k.Sources, k.Refresh}
}

// Commands implements ui.View.
func (v *Templates) Commands() []ui.Command {
	return []ui.Command{
		{Title: "Templates: create a site from a template", Run: v.startFlow},
		{Title: "Templates: show sources", Run: func() tea.Cmd {
			v.page = pageSources
			return nil
		}},
		{Title: "Templates: update git sources", Run: v.updateSources},
		{Title: "Templates: refresh", Run: v.reload},
	}
}

// Capturing implements ui.View.
func (v *Templates) Capturing() bool {
	return v.form != nil || (v.flow != nil && v.flow.capturing())
}

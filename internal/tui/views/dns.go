package views

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/dns"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

var dnsKeys = struct {
	Up, Down, Open, Back, Create, Delete, Settings, Refresh key.Binding
}{
	Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	Open:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "records")),
	Back:     key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "zones")),
	Create:   key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new record")),
	Delete:   key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "delete")),
	Settings: key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "settings")),
	Refresh:  key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
}

// Messages of the DNS view.
type (
	dnsZonesMsg struct {
		zones []dns.Zone
		err   error
	}
	dnsRecordsMsg struct {
		zone    string
		records []dns.Record
		err     error
	}
	dnsDoneMsg struct {
		text string
		err  error
	}
)

// DNS is the DNS view: zones, then the records of a zone, with create and delete.
type DNS struct {
	ctx     ui.Context
	caps    dns.Capabilities
	zones   []dns.Zone
	zoneGrd *ui.Grid
	records []dns.Record
	recGrd  *ui.Grid
	zone    string // "" = the zone list is shown
	loading bool
	form    *ui.Form
}

var _ ui.View = (*DNS)(nil)

// NewDNS creates the DNS view.
func NewDNS(ctx ui.Context) *DNS {
	return &DNS{
		ctx: ctx,
		zoneGrd: ui.NewGrid(
			ui.GridCol{Title: "ZONE", Min: 12, Flex: 1},
			ui.GridCol{Title: "STATUS", Min: 8},
		),
	}
}

// ID implements ui.View.
func (v *DNS) ID() string { return "dns" }

// Title implements ui.View.
func (v *DNS) Title() string { return "DNS" }

// Init implements ui.View.
func (v *DNS) Init() tea.Cmd {
	v.form = nil
	if !v.ctx.App.DNS.Enabled() {
		return nil
	}
	v.caps = v.ctx.App.DNS.Capabilities()
	if v.zone != "" {
		return v.loadRecords(v.zone)
	}
	return v.loadZones()
}

func (v *DNS) loadZones() tea.Cmd {
	v.loading = true
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			var zones []dns.Zone
			err := ui.Guard(func() (err error) {
				zones, err = a.DNS.Zones(ctx)
				return err
			})
			return dnsZonesMsg{zones: zones, err: err}
		}
	})
}

func (v *DNS) loadRecords(zone string) tea.Cmd {
	v.loading = true
	a, ctx := v.ctx.App, v.ctx.Ctx
	return func() tea.Msg {
		var recs []dns.Record
		err := ui.Guard(func() (err error) {
			recs, err = a.DNS.List(ctx, zone)
			return err
		})
		return dnsRecordsMsg{zone: zone, records: recs, err: err}
	}
}

// buildRecordGrid creates the records grid for the provider's capabilities.
func (v *DNS) buildRecordGrid() {
	cols := []ui.GridCol{
		{Title: "TYPE", Min: 5},
		{Title: "NAME", Min: 12, Flex: 1},
		{Title: "CONTENT", Min: 12, Flex: 2},
		{Title: "TTL", Min: 4, Right: true},
	}
	if v.caps.Proxied {
		cols = append(cols, ui.GridCol{Title: "PROXIED", Min: 7})
	}
	v.recGrd = ui.NewGrid(cols...)
}

func ttlText(ttl int) string {
	if ttl <= 1 {
		return "auto"
	}
	return strconv.Itoa(ttl)
}

// selected returns the record under the cursor, or nil.
func (v *DNS) selected() *dns.Record {
	if v.recGrd == nil || v.recGrd.Cursor >= len(v.records) {
		return nil
	}
	return &v.records[v.recGrd.Cursor]
}

// Update implements ui.View.
func (v *DNS) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.Init()
	case dnsZonesMsg:
		v.loading = false
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		v.zones = msg.zones
		rows := make([][]string, len(msg.zones))
		for i, z := range msg.zones {
			rows[i] = []string{z.Name, z.Status}
		}
		v.zoneGrd.SetRows(rows)
	case dnsRecordsMsg:
		v.loading = false
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		if msg.zone != v.zone {
			return v, nil
		}
		v.records = msg.records
		cursor := 0
		if v.recGrd != nil {
			cursor = v.recGrd.Cursor
		}
		v.buildRecordGrid()
		rows := make([][]string, len(msg.records))
		for i, r := range msg.records {
			row := []string{r.Type, r.Name, r.Content, ttlText(r.TTL)}
			if v.caps.Proxied {
				p := "-"
				if r.Proxied != nil {
					p = ui.YesNo(*r.Proxied)
				}
				row = append(row, p)
			}
			rows[i] = row
		}
		v.recGrd.Cursor = cursor
		v.recGrd.SetRows(rows)
	case dnsDoneMsg:
		if msg.err != nil {
			return v, tea.Batch(ui.Err(msg.err), v.loadRecords(v.zone))
		}
		return v, tea.Batch(ui.Status(msg.text), v.loadRecords(v.zone))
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

func (v *DNS) listKey(msg tea.KeyPressMsg) tea.Cmd {
	k := dnsKeys
	if !v.ctx.App.DNS.Enabled() {
		if key.Matches(msg, k.Settings) {
			return ui.Msg(ui.SwitchViewMsg{ID: "settings"})
		}
		return nil
	}
	grid := v.zoneGrd
	if v.zone != "" && v.recGrd != nil {
		grid = v.recGrd
	}
	switch {
	case key.Matches(msg, k.Up):
		grid.Move(-1)
	case key.Matches(msg, k.Down):
		grid.Move(1)
	case key.Matches(msg, k.Open):
		if v.zone == "" && v.zoneGrd.Cursor < len(v.zones) {
			v.zone, v.recGrd, v.records = v.zones[v.zoneGrd.Cursor].Name, nil, nil
			return v.loadRecords(v.zone)
		}
	case key.Matches(msg, k.Back):
		v.zone = ""
	case key.Matches(msg, k.Create):
		return v.openCreate()
	case key.Matches(msg, k.Delete):
		return v.remove()
	case key.Matches(msg, k.Settings):
		return ui.Msg(ui.SwitchViewMsg{ID: "settings"})
	case key.Matches(msg, k.Refresh):
		return v.Init()
	}
	return nil
}

// openCreate shows the record form; the proxied toggle only exists when the provider can proxy.
func (v *DNS) openCreate() tea.Cmd {
	if v.zone == "" {
		return ui.Status("Open a zone first.")
	}
	types := v.caps.Types
	if len(types) == 0 {
		types = []string{dns.TypeA, dns.TypeAAAA, dns.TypeCNAME, dns.TypeTXT}
	}
	ttlHint := "empty = the default from the config"
	if v.caps.MinTTL > 1 {
		ttlHint += fmt.Sprintf(" (at least %d)", v.caps.MinTTL)
	}
	name := ui.Text("name", "Name", "", "full name, e.g. www."+v.zone)
	name.Required = true
	fields := []*ui.Field{
		name,
		ui.Choice("type", "Type", types, dns.TypeA),
		ui.Text("content", "Content", "", "empty = this server's public IP (A/AAAA)"),
		ui.Text("ttl", "TTL", "", ttlHint),
	}
	if v.caps.Proxied {
		fields = append(fields, ui.Toggle("proxied", "Proxied", v.ctx.App.Config.DNS.Proxied, "send traffic through the provider"))
	}
	v.form = ui.NewForm("New record in "+v.zone, fields...)
	return nil
}

func (v *DNS) formKey(msg tea.KeyPressMsg) tea.Cmd {
	submit, cancel := v.form.Update(msg)
	switch {
	case cancel:
		v.form = nil
	case submit:
		if p := v.form.Validate(); p != "" {
			v.form.Err = p
			return nil
		}
		req := dns.CreateRequest{Name: v.form.Value("name"), Type: v.form.Value("type"), Content: v.form.Value("content")}
		if s := v.form.Value("ttl"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				v.form.Err = "TTL must be a whole number of seconds."
				return nil
			}
			req.TTL = n
		}
		if v.caps.Proxied {
			on := v.form.On("proxied")
			req.Proxied = &on
		}
		v.form = nil
		return v.create(req)
	}
	return nil
}

// create upserts the record in the task modal (the public IP lookup can take a moment).
func (v *DNS) create(req dns.CreateRequest) tea.Cmd {
	a := v.ctx.App
	var res *dns.ChangeResult
	return ui.Msg(ui.TaskMsg{
		Title: "Saving " + req.Name,
		Run: func(ctx context.Context, sink progress.Sink) (err error) {
			sink.Step(fmt.Sprintf("Saving the %s record %s...", strings.ToUpper(req.Type), req.Name))
			res, err = a.DNS.Upsert(ctx, req)
			return err
		},
		Done: func(err error) tea.Msg {
			text := ""
			if res != nil && res.Record != nil {
				verb := map[string]string{"created": "Created", "updated": "Updated", "unchanged": "Already up to date:"}[res.Action]
				text = fmt.Sprintf("%s %s %s %s.", verb, res.Record.Type, res.Record.Name, res.Record.Content)
			}
			return dnsDoneMsg{text: text, err: err}
		},
	})
}

// remove confirms and deletes the records named like the selected one.
func (v *DNS) remove() tea.Cmd {
	r := v.selected()
	if r == nil {
		return nil
	}
	name, typ, a := r.Name, r.Type, v.ctx.App
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Delete the %s record(s) named %s?", typ, name),
		Detail:   fmt.Sprintf("%s %s -> %s", r.Type, r.Name, r.Content),
		OnYes: func() tea.Cmd {
			return ui.Msg(ui.TaskMsg{
				Title: "Deleting " + name,
				Run: func(ctx context.Context, sink progress.Sink) error {
					_, err := a.DNS.Delete(ctx, name, typ)
					return err
				},
				Done: func(err error) tea.Msg { return dnsDoneMsg{text: "Deleted " + typ + " " + name + ".", err: err} },
			})
		},
	})
}

// Render implements ui.View.
func (v *DNS) Render(width, height int) string {
	t := v.ctx.Theme
	if !v.ctx.App.DNS.Enabled() {
		return v.renderSetup(width)
	}
	if v.form != nil {
		return strings.Join(v.form.View(t, width), "\n")
	}
	if v.zone == "" {
		lines := []string{t.Title.Render("DNS") + t.Muted.Render("  provider "+v.ctx.App.Config.DNS.Provider+" · enter opens a zone"), ""}
		switch {
		case v.loading && len(v.zones) == 0:
			lines = append(lines, t.Muted.Render("Loading zones..."))
		case len(v.zones) == 0:
			lines = append(lines, t.Muted.Render("The provider returned no zones for this account."))
		default:
			lines = append(lines, v.zoneGrd.View(t, width, height-len(lines))...)
		}
		return strings.Join(lines, "\n")
	}
	lines := []string{t.Title.Render(v.zone) + t.Muted.Render(fmt.Sprintf("  %d records", len(v.records))), ""}
	switch {
	case v.recGrd == nil:
		lines = append(lines, t.Muted.Render("Loading records..."))
	case len(v.records) == 0:
		lines = append(lines, t.Muted.Render("No records. Press n to create one."))
	default:
		lines = append(lines, v.recGrd.View(t, width, height-len(lines))...)
	}
	return strings.Join(lines, "\n")
}

// renderSetup explains how to configure a provider.
func (v *DNS) renderSetup(width int) string {
	t := v.ctx.Theme
	lines := []string{t.Title.Render("DNS"), "", t.Warn.Render("No DNS provider is configured."), ""}
	lines = append(lines, ui.Wrap("Pick a provider with the setting dns.provider (Settings view, or `webman config set dns.provider <name>`), then put its secret in "+v.ctx.App.Paths.CredentialsFile+".", width)...)
	lines = append(lines, "", t.Header.Render("Available providers"))
	for _, p := range dns.Providers() {
		lines = append(lines, "  "+t.Accent.Render(p.Name)+t.Muted.Render("  "+p.Description))
		if len(p.SecretKeys) > 0 {
			lines = append(lines, "    "+t.Muted.Render("credentials.yaml keys: "+strings.Join(p.SecretKeys, ", ")))
		}
		if len(p.OptionKeys) > 0 {
			lines = append(lines, "    "+t.Muted.Render("config options: "+strings.Join(p.OptionKeys, ", ")))
		}
	}
	lines = append(lines, "", t.Muted.Render("Press s to open Settings."))
	return strings.Join(lines, "\n")
}

// Keys implements ui.View.
func (v *DNS) Keys() []key.Binding {
	k := dnsKeys
	switch {
	case v.form != nil:
		return nil
	case !v.ctx.App.DNS.Enabled():
		return []key.Binding{k.Settings}
	case v.zone == "":
		return []key.Binding{k.Up, k.Down, k.Open, k.Settings, k.Refresh}
	}
	return []key.Binding{k.Back, k.Create, k.Delete, k.Refresh}
}

// Commands implements ui.View.
func (v *DNS) Commands() []ui.Command {
	return []ui.Command{
		{Title: "DNS: new record", Run: v.openCreate},
		{Title: "DNS: delete selected record", Run: v.remove},
		{Title: "DNS: open settings", Run: func() tea.Cmd { return ui.Msg(ui.SwitchViewMsg{ID: "settings"}) }},
		{Title: "DNS: refresh", Run: v.Init},
	}
}

// Capturing implements ui.View.
func (v *DNS) Capturing() bool { return v.form != nil }

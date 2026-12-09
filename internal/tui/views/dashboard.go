package views

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/tui/ui"
	"github.com/LucasionGS/webman/internal/webserver"
)

// DASHBOARD_HISTORY is how many recent changes the dashboard lists.
const DASHBOARD_HISTORY = 5

var dashboardKeys = struct {
	Refresh, Sites, History key.Binding
}{
	Refresh: key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "refresh")),
	Sites:   key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "sites")),
	History: key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "history")),
}

// dashboardLoadedMsg delivers everything the dashboard shows.
type dashboardLoadedMsg struct {
	dash    *app.Dashboard
	dashErr error
	test    *webserver.TestResult
	testErr error
	history []history.Entry
	histErr error
}

// Dashboard is the Dashboard view: nginx status and config test, site counts, certificates needing attention and the latest changes.
type Dashboard struct {
	ctx     ui.Context
	data    *dashboardLoadedMsg
	loading bool
}

var _ ui.View = (*Dashboard)(nil)

// NewDashboard creates the Dashboard view.
func NewDashboard(ctx ui.Context) *Dashboard {
	return &Dashboard{ctx: ctx}
}

// ID implements ui.View.
func (v *Dashboard) ID() string { return "dashboard" }

// Title implements ui.View.
func (v *Dashboard) Title() string { return "Dashboard" }

// Init implements ui.View.
func (v *Dashboard) Init() tea.Cmd { return v.reload() }

// reload collects the dashboard data after sudo credentials are cached.
func (v *Dashboard) reload() tea.Cmd {
	v.loading = true
	a, ctx := v.ctx.App, v.ctx.Ctx
	return ui.Priv(func() tea.Cmd {
		return func() tea.Msg {
			out := &dashboardLoadedMsg{}
			out.dashErr = ui.Guard(func() (err error) {
				out.dash, err = a.Dashboard(ctx)
				return err
			})
			if out.dashErr != nil {
				// Fall back to the server status alone when the combined data fails.
				var st *webserver.Status
				if err := ui.Guard(func() (err error) {
					st, err = a.Web.Status(ctx)
					return err
				}); err == nil {
					out.dash = &app.Dashboard{Server: st, Sites: st.SiteCount, EnabledSites: st.EnabledSites, Errors: []string{out.dashErr.Error()}}
					out.dashErr = nil
				}
			}
			out.testErr = ui.Guard(func() (err error) {
				out.test, err = a.Web.Test(ctx)
				return err
			})
			out.histErr = ui.Guard(func() (err error) {
				out.history, err = a.History.List(ctx)
				return err
			})
			return *out
		}
	})
}

// Update implements ui.View.
func (v *Dashboard) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.reload()
	case dashboardLoadedMsg:
		v.loading = false
		v.data = &msg
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, dashboardKeys.Refresh):
			return v, v.reload()
		case key.Matches(msg, dashboardKeys.Sites):
			return v, ui.Msg(ui.SwitchViewMsg{ID: "sites"})
		case key.Matches(msg, dashboardKeys.History):
			return v, ui.Msg(ui.SwitchViewMsg{ID: "history"})
		}
	}
	return v, nil
}

// Render implements ui.View.
func (v *Dashboard) Render(width, height int) string {
	t := v.ctx.Theme
	if v.data == nil {
		return t.Muted.Render("Loading...")
	}
	d := v.data
	var lines []string
	section := func(title string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, t.Title.Render(title))
	}
	row := func(label, value string) {
		lines = append(lines, "  "+t.Muted.Render(ui.PadRight(label, 13))+value)
	}

	// nginx
	section("nginx")
	switch {
	case d.dashErr != nil:
		row("Status", t.Error.Render(ui.Truncate(d.dashErr.Error(), width-16)))
	case d.dash.Server == nil:
		row("Status", t.Error.Render("unknown"))
	case !d.dash.Server.Installed:
		row("Status", t.Error.Render("not installed"))
		row("Install", ui.Truncate(v.ctx.App.OS.InstallHint("nginx"), width-16))
	default:
		st := d.dash.Server
		state := t.Error.Render("● stopped")
		if st.Running {
			state = t.OK.Render("● running")
			if st.PID > 0 {
				state += fmt.Sprintf(" (pid %d)", st.PID)
			}
			if !st.Since.IsZero() {
				state += t.Muted.Render(", since " + st.Since.Local().Format("2006-01-02 15:04"))
			}
		}
		row("Status", state)
		if st.Version != "" {
			row("Version", st.Version)
		}
		row("At boot", ui.YesNo(st.Enabled))
	}
	switch {
	case d.testErr != nil:
		row("Config test", t.Warn.Render("could not run: "+ui.Truncate(d.testErr.Error(), width-30)))
	case d.test == nil:
	case d.test.OK:
		row("Config test", t.OK.Render("✓ valid"))
	default:
		first := strings.SplitN(strings.TrimSpace(d.test.Output), "\n", 2)[0]
		row("Config test", t.Error.Render("✗ failed")+" "+t.Muted.Render(ui.Truncate(first, width-26)))
	}

	if d.dash != nil {
		for _, e := range d.dash.Errors {
			lines = append(lines, "  "+t.Warn.Render("! ")+t.Muted.Render(ui.Truncate(e, width-6)))
		}
	}

	// Sites
	section("Sites")
	if d.dash != nil {
		row("Total", fmt.Sprintf("%d", d.dash.Sites))
		row("Enabled", t.OK.Render(fmt.Sprintf("%d", d.dash.EnabledSites)))
		row("Disabled", fmt.Sprintf("%d", d.dash.Sites-d.dash.EnabledSites))
	}

	// Certificates
	if d.dash != nil && len(d.dash.CertsExpiring) > 0 {
		section("Certificates needing attention")
		for _, c := range d.dash.CertsExpiring {
			days := fmt.Sprintf("%dd left", c.DaysLeft)
			if c.DaysLeft < 0 {
				days = "expired"
			}
			lines = append(lines, "  "+t.Warn.Render(ui.PadRight(c.Name, 28))+t.Muted.Render(days+"  "+c.Status))
		}
	}

	// History
	section("Recent changes")
	switch {
	case d.histErr != nil:
		lines = append(lines, "  "+t.Muted.Render(ui.Truncate("Could not load the history: "+d.histErr.Error(), width-4)))
	case len(d.history) == 0:
		lines = append(lines, "  "+t.Muted.Render("No changes recorded yet."))
	default:
		for i, e := range d.history {
			if i == DASHBOARD_HISTORY {
				break
			}
			when := e.Time.Local().Format("01-02 15:04")
			status := e.Status
			if status == history.StatusApplied {
				status = ""
			}
			line := fmt.Sprintf("  %s  %s", t.Muted.Render(when), e.Summary)
			if status != "" {
				line += "  " + t.Warn.Render(status)
			}
			lines = append(lines, ui.Truncate(line, width))
		}
	}
	if v.loading {
		lines = append(lines, "", t.Muted.Render("Refreshing..."))
	}
	return strings.Join(lines, "\n")
}

// Keys implements ui.View.
func (v *Dashboard) Keys() []key.Binding {
	k := dashboardKeys
	return []key.Binding{k.Refresh, k.Sites, k.History}
}

// Commands implements ui.View.
func (v *Dashboard) Commands() []ui.Command {
	return []ui.Command{{Title: "Dashboard: refresh", Run: v.reload}}
}

// Capturing implements ui.View.
func (v *Dashboard) Capturing() bool { return false }

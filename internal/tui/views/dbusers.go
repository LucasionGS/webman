package views

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

var userKeys = struct {
	Up, Down, New, Drop, Passwd, Grants, Grant, Revoke, Back, Refresh key.Binding
}{
	Up:      key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:    key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	New:     key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new user")),
	Drop:    key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "drop")),
	Passwd:  key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "password")),
	Grants:  key.NewBinding(key.WithKeys("enter", "g"), key.WithHelp("enter", "show grants")),
	Grant:   key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "grant")),
	Revoke:  key.NewBinding(key.WithKeys("V"), key.WithHelp("V", "revoke")),
	Back:    key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),
	Refresh: key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
}

// Messages of the users screen.
type (
	dbUsersMsg struct {
		profile string
		list    []db.User
		err     error
	}
	// dbPasswordMsg shows a generated password once and refreshes the list.
	dbPasswordMsg struct {
		text string
	}
)

// usersPane is the users screen.
type usersPane struct {
	grid *ui.Grid
	list []db.User
}

func newUsersPane() *usersPane {
	return &usersPane{grid: ui.NewGrid(
		ui.GridCol{Title: "USER", Min: 8, Flex: 1},
		ui.GridCol{Title: "HOST", Min: 8},
	)}
}

func (p *usersPane) set(list []db.User) {
	p.list = list
	rows := make([][]string, len(list))
	for i, u := range list {
		rows[i] = []string{u.Name, u.Host}
	}
	p.grid.SetRows(rows)
}

func (p *usersPane) selected() (db.User, bool) {
	if p.grid.Cursor < len(p.list) {
		return p.list[p.grid.Cursor], true
	}
	return db.User{}, false
}

func (p *usersPane) render(v *Databases, width, height int) []string {
	t := v.ctx.Theme
	if len(p.list) == 0 {
		if v.loading || v.err != nil {
			return nil
		}
		return []string{t.Muted.Render("No users.")}
	}
	return p.grid.View(t, width, height)
}

func (p *usersPane) keys(v *Databases) []key.Binding {
	k := userKeys
	keys := []key.Binding{k.Back, k.New, k.Drop, k.Passwd, k.Grants}
	if v.caps.Grants {
		keys = append(keys, k.Grant, k.Revoke)
	}
	return keys
}

// openUsers shows the users screen.
func (v *Databases) openUsers() tea.Cmd {
	if !v.caps.Users {
		return ui.Err(apperr.Failed("This database engine does not manage users here."))
	}
	if v.screen != scrSQL && v.screen != scrUsers {
		v.from = v.screen
	}
	v.screen = scrUsers
	return v.loadUsers()
}

func (v *Databases) loadUsers() tea.Cmd {
	v.loading = true
	a, ctx, profile := v.ctx.App, v.ctx.Ctx, v.profile
	return func() tea.Msg {
		var list []db.User
		err := v.call(func() (err error) {
			list, err = a.DB.Users(ctx, profile)
			return err
		})
		return dbUsersMsg{profile: profile, list: list, err: err}
	}
}

// userLabel formats an account.
func userLabel(u db.User) string {
	if u.Host == "" {
		return u.Name
	}
	return u.Name + "@" + u.Host
}

func (v *Databases) usersKey(msg tea.KeyPressMsg) tea.Cmd {
	k := userKeys
	p := v.users
	u, haveUser := p.selected()
	a, ctx, profile := v.ctx.App, v.ctx.Ctx, v.profile
	switch {
	case key.Matches(msg, k.Up):
		p.grid.Move(-1)
	case key.Matches(msg, k.Down):
		p.grid.Move(1)
	case key.Matches(msg, k.Refresh):
		return v.loadUsers()
	case key.Matches(msg, k.New):
		name := ui.Text("name", "Name", "", "user name")
		name.Required = true
		fields := []*ui.Field{name}
		if v.caps.UserHosts {
			fields = append(fields, ui.Text("host", "Host", "localhost", "where the user may connect from, % = anywhere"))
		}
		pw := ui.Text("password", "Password", "", "empty = generate one (shown once)")
		pw.Secret = true
		v.form = ui.NewForm("Create a database user", append(fields, pw)...)
		v.action = formCreateUser
	case !haveUser:
		return nil
	case key.Matches(msg, k.Passwd):
		pw := ui.Text("password", "Password", "", "empty = generate one (shown once)")
		pw.Secret = true
		v.form, v.action, v.formTarget = ui.NewForm("New password for "+userLabel(u), pw), formPasswd, u
	case key.Matches(msg, k.Drop):
		return ui.Msg(ui.ConfirmMsg{
			Question: fmt.Sprintf("Drop database user %s?", userLabel(u)),
			OnYes: func() tea.Cmd {
				return func() tea.Msg {
					err := v.call(func() error { return a.DB.DropUser(ctx, profile, u) })
					return dbDoneMsg{text: "Dropped user " + userLabel(u) + ".", err: err, reload: "users"}
				}
			},
		})
	case key.Matches(msg, k.Grants):
		return func() tea.Msg {
			var lines []string
			err := v.call(func() (err error) {
				lines, err = a.DB.Grants(ctx, profile, u)
				return err
			})
			if err != nil {
				return ui.ErrMsg{Err: err}
			}
			return ui.InfoMsg{Title: "Grants of " + userLabel(u), Text: strings.Join(lines, "\n")}
		}
	case key.Matches(msg, k.Grant), key.Matches(msg, k.Revoke):
		if !v.caps.Grants {
			return ui.Err(apperr.Failed("This database engine does not manage grants here."))
		}
		dbs := []string{"*"}
		for _, d := range v.dbs {
			if !d.System {
				dbs = append(dbs, d.Name)
			}
		}
		title, action := "Grant privileges to "+userLabel(u), formGrant
		if key.Matches(msg, k.Revoke) {
			title, action = "Revoke privileges from "+userLabel(u), formRevoke
		}
		v.form = ui.NewForm(title,
			ui.Choice("database", "Database", dbs, "*"),
			ui.Text("privileges", "Privileges", "ALL", "comma separated: "+strings.Join(v.caps.Privileges, ", ")),
		)
		v.action, v.formTarget = action, u
	}
	return nil
}

// submitUserForm applies the user forms.
func (v *Databases) submitUserForm() tea.Cmd {
	f, a, ctx, profile := v.form, v.ctx.App, v.ctx.Ctx, v.profile
	v.form = nil
	switch v.action {
	case formCreateUser, formPasswd:
		u := v.formTarget
		if v.action == formCreateUser {
			u = db.User{Name: f.Value("name"), Host: f.Value("host")}
			if v.caps.UserHosts && u.Host == "" {
				u.Host = "localhost"
			}
		}
		password, generated := f.Value("password"), false
		if password == "" {
			pw, err := db.GeneratePassword(0)
			if err != nil {
				return ui.Err(err)
			}
			password, generated = pw, true
		}
		create := v.action == formCreateUser
		return func() tea.Msg {
			err := v.call(func() error {
				if create {
					return a.DB.CreateUser(ctx, profile, u, password)
				}
				return a.DB.SetPassword(ctx, profile, u, password)
			})
			if err != nil {
				return dbDoneMsg{err: err, reload: "users"}
			}
			done := "Changed the password of " + userLabel(u) + "."
			if create {
				done = "Created user " + userLabel(u) + "."
			}
			if generated {
				done += "\n\nPassword: " + password + "\n\nIt is shown only once and is not stored by webman."
				return dbPasswordMsg{text: done}
			}
			return dbDoneMsg{text: done, reload: "users"}
		}
	case formGrant, formRevoke:
		var privs []string
		for _, s := range strings.FieldsFunc(f.Value("privileges"), func(r rune) bool { return r == ',' || r == ' ' }) {
			privs = append(privs, strings.ToUpper(s))
		}
		g := db.GrantSpec{User: v.formTarget, Database: f.Value("database"), Privileges: privs}
		grant := v.action == formGrant
		do := func() tea.Msg {
			err := v.call(func() error {
				if grant {
					return a.DB.Grant(ctx, profile, g)
				}
				return a.DB.Revoke(ctx, profile, g)
			})
			verb := map[bool]string{true: "Granted", false: "Revoked"}[grant]
			return dbDoneMsg{text: fmt.Sprintf("%s %s on %s.* for %s.", verb, strings.Join(privs, ", "), g.Database, userLabel(g.User)), err: err, reload: "users"}
		}
		if grant {
			return do
		}
		return ui.Msg(ui.ConfirmMsg{
			Question: fmt.Sprintf("Revoke %s on %s.* from %s?", strings.Join(privs, ", "), g.Database, userLabel(g.User)),
			OnYes:    func() tea.Cmd { return do },
		})
	}
	return nil
}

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

type dbScreen int

const (
	scrProfiles dbScreen = iota
	scrDatabases
	scrTables
	scrRows
	scrSQL
	scrUsers
)

var dbKeys = struct {
	Up, Down, Left, Right, Open, Back, New, Drop, SQL, Users, Dump, Import, Refresh, Filter, Sort,
	Edit, Insert, Delete, NextPage, PrevPage, Full, System key.Binding
}{
	Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	Left:     key.NewBinding(key.WithKeys("left", "h"), key.WithHelp("←/h", "column")),
	Right:    key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "column")),
	Open:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
	Back:     key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back")),
	New:      key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new")),
	Drop:     key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "drop")),
	SQL:      key.NewBinding(key.WithKeys("Q"), key.WithHelp("Q", "SQL")),
	Users:    key.NewBinding(key.WithKeys("U"), key.WithHelp("U", "users")),
	Dump:     key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "dump")),
	Import:   key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "import")),
	Refresh:  key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "refresh")),
	Filter:   key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
	Sort:     key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "sort")),
	Edit:     key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit cell")),
	Insert:   key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "insert")),
	Delete:   key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "delete row")),
	NextPage: key.NewBinding(key.WithKeys("pgdown", "n"), key.WithHelp("pgdn", "next page")),
	PrevPage: key.NewBinding(key.WithKeys("pgup", "p"), key.WithHelp("pgup", "prev page")),
	Full:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "full value")),
	System:   key.NewBinding(key.WithKeys("S"), key.WithHelp("S", "system dbs")),
}

// Messages of the Databases view.
type (
	dbProfilesMsg  struct{ list []db.ProfileInfo }
	dbDatabasesMsg struct {
		profile string
		list    []db.Database
		err     error
	}
	dbTablesMsg struct {
		profile, database string
		list              []db.Table
		err               error
	}
	dbRowsMsg struct {
		profile, database, table string
		schema                   *db.TableSchema
		page                     *db.RowPage
		err                      error
	}
	dbPlanMsg struct {
		st  *db.Statement
		err error
	}
	// dbDoneMsg reports a finished action; reload names what to refresh ("databases", "tables", "rows", "users").
	dbDoneMsg struct {
		text   string
		err    error
		reload string
	}
)

// formAction is what the open form is for.
type formAction int

const (
	formNone formAction = iota
	formCreateDB
	formEditCell
	formInsert
	formDump
	formImport
	formCreateUser
	formPasswd
	formGrant
	formRevoke
)

// Databases is the Databases view: profile → databases → tables → row grid, with an SQL pane and a users screen.
type Databases struct {
	ctx    ui.Context
	screen dbScreen

	profiles []db.ProfileInfo
	profGrid *ui.Grid
	profile  string
	caps     db.Capabilities

	dbs        []db.Database
	dbGrid     *ui.Grid
	showSystem bool
	database   string

	tables  []db.Table
	tblGrid *ui.Grid
	table   string

	schema  *db.TableSchema
	page    *db.RowPage
	rowGrid *ui.Grid
	where   string
	sort    db.Sort
	offset  int

	sql   *sqlPane
	users *usersPane

	loading bool
	err     error

	form       *ui.Form
	action     formAction
	editRow    int      // formEditCell: row index in page
	editCol    int      // formEditCell: column index in page
	formTarget db.User  // user forms: the user acted on
	from       dbScreen // the screen the SQL pane or users screen was opened from
}

var _ ui.View = (*Databases)(nil)

// NewDatabases creates the Databases view.
func NewDatabases(ctx ui.Context) *Databases {
	v := &Databases{ctx: ctx}
	v.profGrid = ui.NewGrid(
		ui.GridCol{Title: "PROFILE", Min: 8, Max: 24},
		ui.GridCol{Title: "ENGINE", Min: 7},
		ui.GridCol{Title: "CONNECTION", Min: 10, Flex: 1},
		ui.GridCol{Title: "DEFAULT", Min: 7},
	)
	v.dbGrid = ui.NewGrid(
		ui.GridCol{Title: "DATABASE", Min: 10, Flex: 1},
		ui.GridCol{Title: "TABLES", Min: 6, Right: true},
		ui.GridCol{Title: "SIZE", Min: 8, Right: true},
	)
	v.dbGrid.Tone = func(row, col int) ui.Tone {
		if list := v.visibleDBs(); row < len(list) && list[row].System {
			return ui.ToneMuted
		}
		return ui.ToneNormal
	}
	v.tblGrid = ui.NewGrid(
		ui.GridCol{Title: "TABLE", Min: 10, Flex: 1},
		ui.GridCol{Title: "KIND", Min: 5},
		ui.GridCol{Title: "ENGINE", Min: 6},
		ui.GridCol{Title: "ROWS", Min: 6, Right: true},
		ui.GridCol{Title: "SIZE", Min: 8, Right: true},
		ui.GridCol{Title: "KEY", Min: 3},
	)
	v.sql = newSQLPane()
	v.users = newUsersPane()
	return v
}

// ID implements ui.View.
func (v *Databases) ID() string { return "databases" }

// Title implements ui.View.
func (v *Databases) Title() string { return "Databases" }

// Init implements ui.View.
func (v *Databases) Init() tea.Cmd {
	v.form = nil
	a := v.ctx.App
	v.loading = true
	return func() tea.Msg { return dbProfilesMsg{list: a.DB.Profiles()} }
}

// service runs fn against the DB service, converting a panic to an error.
func (v *Databases) call(fn func() error) error { return ui.Guard(fn) }

// reloadCurrent refreshes the data of the current screen.
func (v *Databases) reloadCurrent() tea.Cmd {
	switch v.screen {
	case scrDatabases:
		return v.loadDatabases()
	case scrTables:
		return v.loadTables()
	case scrRows:
		return v.loadRows()
	case scrUsers:
		return v.loadUsers()
	}
	return v.Init()
}

func (v *Databases) loadDatabases() tea.Cmd {
	v.loading = true
	a, ctx, profile := v.ctx.App, v.ctx.Ctx, v.profile
	return func() tea.Msg {
		var list []db.Database
		err := v.call(func() (err error) {
			list, err = a.DB.Databases(ctx, profile)
			return err
		})
		return dbDatabasesMsg{profile: profile, list: list, err: err}
	}
}

func (v *Databases) loadTables() tea.Cmd {
	v.loading = true
	a, ctx, profile, database := v.ctx.App, v.ctx.Ctx, v.profile, v.database
	return func() tea.Msg {
		var list []db.Table
		err := v.call(func() (err error) {
			list, err = a.DB.Tables(ctx, profile, database)
			return err
		})
		return dbTablesMsg{profile: profile, database: database, list: list, err: err}
	}
}

func (v *Databases) loadRows() tea.Cmd {
	v.loading = true
	a, ctx, profile, database, table := v.ctx.App, v.ctx.Ctx, v.profile, v.database, v.table
	q := db.RowsQuery{DB: database, Table: table, Where: v.where, Offset: v.offset}
	if v.sort.Column != "" {
		q.Sort = []db.Sort{v.sort}
	}
	return func() tea.Msg {
		out := dbRowsMsg{profile: profile, database: database, table: table}
		out.err = v.call(func() (err error) {
			out.page, err = a.DB.Rows(ctx, profile, q)
			return err
		})
		if out.err == nil {
			_ = v.call(func() (err error) {
				out.schema, err = a.DB.Describe(ctx, profile, database, table)
				return err
			})
		}
		return out
	}
}

// visibleDBs lists the databases shown (system databases only when toggled).
func (v *Databases) visibleDBs() []db.Database {
	if v.showSystem {
		return v.dbs
	}
	var out []db.Database
	for _, d := range v.dbs {
		if !d.System {
			out = append(out, d)
		}
	}
	return out
}

func (v *Databases) fillDatabases() {
	list := v.visibleDBs()
	rows := make([][]string, len(list))
	for i, d := range list {
		size := "-"
		if v.caps.Sizes {
			size = ui.Bytes(d.SizeBytes)
		}
		rows[i] = []string{d.Name, fmt.Sprint(d.Tables), size}
	}
	v.dbGrid.SetRows(rows)
}

func (v *Databases) fillTables() {
	rows := make([][]string, len(v.tables))
	for i, t := range v.tables {
		size := "-"
		if v.caps.Sizes {
			size = ui.Bytes(t.SizeBytes)
		}
		keyed := "no"
		if t.HasKey {
			keyed = "yes"
		}
		rows[i] = []string{t.Name, t.Kind, t.Engine, fmt.Sprint(t.Rows), size, keyed}
	}
	v.tblGrid.SetRows(rows)
}

// dbCell is how a value is shown in a grid cell.
func dbCell(val db.Value) string {
	switch {
	case val.Null:
		return "NULL"
	case val.Binary:
		return "0x" + val.Text
	}
	return val.Text
}

// dbFull is a value as shown in full.
func dbFull(val db.Value) string {
	if val.Null {
		return "NULL"
	}
	if val.Binary {
		return "0x" + val.Text + "  (binary)"
	}
	return val.Text
}

// buildRowGrid fills the row grid from the loaded page, keeping the cursor.
func (v *Databases) buildRowGrid() {
	p := v.page
	cursor, colCursor := 0, 0
	if v.rowGrid != nil {
		cursor, colCursor = v.rowGrid.Cursor, v.rowGrid.ColCursor
	}
	cols := make([]ui.GridCol, len(p.Columns))
	for i, c := range p.Columns {
		title := c
		if v.sort.Column == c {
			title += map[bool]string{true: " ▼", false: " ▲"}[v.sort.Desc]
		}
		cols[i] = ui.GridCol{Title: title, Min: 4, Max: 40}
	}
	g := ui.NewGrid(cols...)
	g.ColCursor = max(0, min(colCursor, len(cols)-1))
	g.Tone = func(row, col int) ui.Tone {
		if v.page != nil && row < len(v.page.Rows) && col < len(v.page.Rows[row]) && v.page.Rows[row][col].Null {
			return ui.ToneMuted
		}
		return ui.ToneNormal
	}
	rows := make([][]string, len(p.Rows))
	for i, r := range p.Rows {
		rows[i] = make([]string, len(r))
		for j, val := range r {
			rows[i][j] = dbCell(val)
		}
	}
	g.SetRows(rows)
	g.Cursor = max(0, min(cursor, len(rows)-1))
	v.rowGrid = g
}

// Update implements ui.View.
func (v *Databases) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.reloadCurrent()
	case dbProfilesMsg:
		v.loading = false
		v.profiles = msg.list
		rows := make([][]string, len(msg.list))
		for i, p := range msg.list {
			conn := p.Auth
			switch {
			case p.Socket != "":
				conn += " " + p.Socket
			case p.Host != "":
				conn += " " + p.Host
			}
			if p.User != "" {
				conn = p.User + " · " + conn
			}
			def := ""
			if p.Default {
				def = "yes"
			}
			rows[i] = []string{p.Name, p.Engine, conn, def}
		}
		v.profGrid.SetRows(rows)
		if v.screen == scrProfiles && len(msg.list) == 1 && v.profile == "" {
			return v, v.chooseProfile(0)
		}
	case dbDatabasesMsg:
		return v, v.loaded(msg.err, msg.profile == v.profile, func() {
			v.dbs = msg.list
			v.fillDatabases()
		})
	case dbTablesMsg:
		return v, v.loaded(msg.err, msg.profile == v.profile && msg.database == v.database, func() {
			v.tables = msg.list
			v.fillTables()
		})
	case dbRowsMsg:
		return v, v.loaded(msg.err, msg.profile == v.profile && msg.database == v.database && msg.table == v.table, func() {
			v.schema, v.page = msg.schema, msg.page
			v.buildRowGrid()
		})
	case dbUsersMsg:
		return v, v.loaded(msg.err, msg.profile == v.profile, func() { v.users.set(msg.list) })
	case dbHistoryMsg:
		if msg.profile == v.profile {
			v.sql.setHistory(msg.profile, msg.items)
		}
	case dbSQLMsg:
		return v, v.sql.onResult(v, msg)
	case dbPasswordMsg:
		return v, tea.Batch(ui.Msg(ui.InfoMsg{Title: "Database user", Text: msg.text}), v.loadUsers())
	case dbPlanMsg:
		if msg.err != nil {
			return v, ui.Err(msg.err)
		}
		return v, v.confirmChange(msg.st)
	case dbDoneMsg:
		cmds := []tea.Cmd{}
		if msg.err != nil {
			cmds = append(cmds, ui.Err(msg.err))
		}
		if msg.text != "" && msg.err == nil {
			cmds = append(cmds, ui.Status(msg.text))
		}
		switch msg.reload {
		case "databases":
			cmds = append(cmds, v.loadDatabases())
		case "tables":
			cmds = append(cmds, v.loadTables())
		case "rows":
			cmds = append(cmds, v.loadRows())
		case "users":
			cmds = append(cmds, v.loadUsers())
		}
		return v, tea.Batch(cmds...)
	case tea.PasteMsg:
		switch {
		case v.form != nil:
			v.form.Update(msg)
		case v.screen == scrSQL:
			v.sql.area.Update(msg)
		}
	case tea.KeyPressMsg:
		switch {
		case v.form != nil:
			return v, v.formKey(msg)
		case v.screen == scrSQL:
			return v, v.sql.key(v, msg)
		}
		return v, v.listKey(msg)
	}
	return v, nil
}

// loaded records the outcome of a load and applies it when it is still relevant.
func (v *Databases) loaded(err error, current bool, apply func()) tea.Cmd {
	if !current {
		return nil
	}
	v.loading = false
	v.err = err
	if err != nil {
		return ui.Err(err)
	}
	apply()
	return nil
}

// chooseProfile enters a profile.
func (v *Databases) chooseProfile(i int) tea.Cmd {
	if i >= len(v.profiles) {
		return nil
	}
	p := v.profiles[i]
	v.profile, v.caps, v.err = p.Name, p.Capabilities, nil
	v.screen = scrDatabases
	v.dbs, v.database = nil, ""
	v.dbGrid.SetRows(nil)
	return v.loadDatabases()
}

// back moves one level up.
func (v *Databases) back() {
	v.err = nil
	switch v.screen {
	case scrDatabases:
		v.screen, v.profile = scrProfiles, ""
	case scrTables:
		v.screen, v.database = scrDatabases, ""
	case scrRows:
		v.screen = scrTables
	case scrSQL, scrUsers:
		v.screen = v.from
	}
}

func (v *Databases) listKey(msg tea.KeyPressMsg) tea.Cmd {
	k := dbKeys
	if key.Matches(msg, k.Back) {
		if v.screen == scrProfiles {
			return nil
		}
		wasUsers, wasSQL := v.screen == scrUsers, v.screen == scrSQL
		v.back()
		if wasUsers || wasSQL {
			return v.reloadCurrent()
		}
		return nil
	}
	switch v.screen {
	case scrProfiles:
		return v.profilesKey(msg)
	case scrDatabases:
		return v.databasesKey(msg)
	case scrTables:
		return v.tablesKey(msg)
	case scrRows:
		return v.rowsKey(msg)
	case scrUsers:
		return v.usersKey(msg)
	}
	return nil
}

func (v *Databases) profilesKey(msg tea.KeyPressMsg) tea.Cmd {
	k := dbKeys
	switch {
	case key.Matches(msg, k.Up):
		v.profGrid.Move(-1)
	case key.Matches(msg, k.Down):
		v.profGrid.Move(1)
	case key.Matches(msg, k.Open):
		return v.chooseProfile(v.profGrid.Cursor)
	case key.Matches(msg, k.Refresh):
		return v.Init()
	}
	return nil
}

// selectedDB returns the database under the cursor, or "".
func (v *Databases) selectedDB() string {
	list := v.visibleDBs()
	if v.dbGrid.Cursor < len(list) {
		return list[v.dbGrid.Cursor].Name
	}
	return ""
}

func (v *Databases) databasesKey(msg tea.KeyPressMsg) tea.Cmd {
	k := dbKeys
	switch {
	case key.Matches(msg, k.Up):
		v.dbGrid.Move(-1)
	case key.Matches(msg, k.Down):
		v.dbGrid.Move(1)
	case key.Matches(msg, k.Open):
		if name := v.selectedDB(); name != "" {
			v.database, v.table = name, ""
			v.screen = scrTables
			v.tables = nil
			v.tblGrid.SetRows(nil)
			return v.loadTables()
		}
	case key.Matches(msg, k.System):
		v.showSystem = !v.showSystem
		v.fillDatabases()
	case key.Matches(msg, k.New):
		return v.openCreateDB()
	case key.Matches(msg, k.Drop):
		return v.dropDB()
	case key.Matches(msg, k.SQL):
		return v.openSQL(v.selectedDB())
	case key.Matches(msg, k.Users):
		return v.openUsers()
	case key.Matches(msg, k.Dump):
		return v.openDump(v.selectedDB())
	case key.Matches(msg, k.Import):
		return v.openImport(v.selectedDB())
	case key.Matches(msg, k.Refresh):
		return v.loadDatabases()
	}
	return nil
}

func (v *Databases) tablesKey(msg tea.KeyPressMsg) tea.Cmd {
	k := dbKeys
	switch {
	case key.Matches(msg, k.Up):
		v.tblGrid.Move(-1)
	case key.Matches(msg, k.Down):
		v.tblGrid.Move(1)
	case key.Matches(msg, k.Open):
		if v.tblGrid.Cursor < len(v.tables) {
			v.table = v.tables[v.tblGrid.Cursor].Name
			v.screen = scrRows
			v.where, v.sort, v.offset, v.page, v.schema, v.rowGrid = "", db.Sort{}, 0, nil, nil, nil
			return v.loadRows()
		}
	case key.Matches(msg, k.SQL):
		return v.openSQL(v.database)
	case key.Matches(msg, k.Dump):
		return v.openDump(v.database)
	case key.Matches(msg, k.Import):
		return v.openImport(v.database)
	case key.Matches(msg, k.Refresh):
		return v.loadTables()
	}
	return nil
}

// pageSize is the number of rows per page as returned by the service.
func (v *Databases) pageSize() int {
	if v.page != nil && v.page.Limit > 0 {
		return v.page.Limit
	}
	return max(1, v.ctx.App.Config.DB.PageSize)
}

func (v *Databases) rowsKey(msg tea.KeyPressMsg) tea.Cmd {
	k := dbKeys
	g := v.rowGrid
	if g == nil {
		if key.Matches(msg, k.Refresh) {
			return v.loadRows()
		}
		return nil
	}
	switch {
	case key.Matches(msg, k.Up):
		g.Move(-1)
	case key.Matches(msg, k.Down):
		g.Move(1)
	case key.Matches(msg, k.Left):
		g.MoveCol(-1)
	case key.Matches(msg, k.Right):
		g.MoveCol(1)
	case key.Matches(msg, k.NextPage):
		p := v.page
		if p != nil && (p.Total < 0 && len(p.Rows) >= v.pageSize() || p.Total >= 0 && int64(v.offset+v.pageSize()) < p.Total) {
			v.offset += v.pageSize()
			g.Cursor = 0
			return v.loadRows()
		}
	case key.Matches(msg, k.PrevPage):
		if v.offset > 0 {
			v.offset = max(0, v.offset-v.pageSize())
			g.Cursor = 0
			return v.loadRows()
		}
	case key.Matches(msg, k.Full):
		if val, ok := v.cellValue(); ok {
			return ui.Msg(ui.InfoMsg{Title: v.page.Columns[g.ColCursor], Text: dbFull(val)})
		}
	case key.Matches(msg, k.Filter):
		return ui.Msg(ui.InputMsg{
			Title: "Filter rows", Prompt: "WHERE", Initial: v.where,
			OnDone: func(value string) tea.Cmd {
				v.where, v.offset = strings.TrimSpace(value), 0
				return v.loadRows()
			},
		})
	case key.Matches(msg, k.Sort):
		if v.page != nil && g.ColCursor < len(v.page.Columns) {
			col := v.page.Columns[g.ColCursor]
			switch {
			case v.sort.Column != col:
				v.sort = db.Sort{Column: col}
			case !v.sort.Desc:
				v.sort.Desc = true
			default:
				v.sort = db.Sort{}
			}
			v.offset = 0
			return v.loadRows()
		}
	case key.Matches(msg, k.Edit):
		return v.openEdit()
	case key.Matches(msg, k.Insert):
		return v.openInsert()
	case key.Matches(msg, k.Delete):
		return v.planDelete()
	case key.Matches(msg, k.SQL):
		return v.openSQL(v.database)
	case key.Matches(msg, k.Refresh):
		return v.loadRows()
	}
	return nil
}

// cellValue returns the value under the grid cursor.
func (v *Databases) cellValue() (db.Value, bool) {
	g := v.rowGrid
	if v.page == nil || g == nil || g.Cursor >= len(v.page.Rows) || g.ColCursor >= len(v.page.Rows[g.Cursor]) {
		return db.Value{}, false
	}
	return v.page.Rows[g.Cursor][g.ColCursor], true
}

// editable explains why the table cannot be changed, or "" when it can.
func (v *Databases) editable(needKey bool) error {
	switch {
	case !v.caps.RowEdit:
		return apperr.Failed("This database engine does not support editing rows here.")
	case v.tableKind() == "view":
		return apperr.Failed("%s is a view, so its rows cannot be edited.", v.table).WithHint("Edit the underlying table instead.")
	case needKey && v.page != nil && len(v.page.Key) == 0:
		return apperr.Failed("%s has no primary key or NOT NULL unique key, so single rows cannot be addressed safely.", v.table).
			WithHint("Add a primary key to the table, or change it with a WHERE clause in the SQL pane (Q).")
	}
	return nil
}

func (v *Databases) tableKind() string {
	for _, t := range v.tables {
		if t.Name == v.table {
			return t.Kind
		}
	}
	return "table"
}

// rowKey builds the key map of a row from the page's key columns.
func (v *Databases) rowKey(row int) map[string]db.Value {
	key := map[string]db.Value{}
	for _, name := range v.page.Key {
		for i, c := range v.page.Columns {
			if c == name {
				key[name] = v.page.Rows[row][i]
			}
		}
	}
	return key
}

func (v *Databases) openEdit() tea.Cmd {
	if err := v.editable(true); err != nil {
		return ui.Err(err)
	}
	val, ok := v.cellValue()
	if !ok {
		return nil
	}
	if val.Binary {
		return ui.Err(apperr.Failed("Binary values cannot be edited here.").WithHint("Use the SQL pane (Q) with an UPDATE statement."))
	}
	v.editRow, v.editCol = v.rowGrid.Cursor, v.rowGrid.ColCursor
	col := v.page.Columns[v.editCol]
	v.form = ui.NewForm(fmt.Sprintf("Edit %s.%s (row %d)", v.table, col, v.editRow+1+v.offset),
		ui.Text("value", "Value", val.Text, "the new value"),
		ui.Toggle("null", "Set NULL", val.Null, "ignore the value and store NULL"),
	)
	v.action = formEditCell
	return nil
}

func (v *Databases) openInsert() tea.Cmd {
	if err := v.editable(false); err != nil {
		return ui.Err(err)
	}
	if v.schema == nil {
		return ui.Err(apperr.Failed("The columns of %s could not be read.", v.table))
	}
	var fields []*ui.Field
	for _, c := range v.schema.Columns {
		hint := c.Type
		switch {
		case c.Extra != "":
			hint += ", " + c.Extra
		case c.Default != nil:
			hint += ", default " + *c.Default
		case c.Nullable:
			hint += ", nullable"
		}
		fields = append(fields, ui.Text(c.Name, c.Name, "", hint))
	}
	v.form = ui.NewForm("Insert into "+v.table+" (empty = default, NULL = null)", fields...)
	v.action = formInsert
	return nil
}

func (v *Databases) planDelete() tea.Cmd {
	if err := v.editable(true); err != nil {
		return ui.Err(err)
	}
	g := v.rowGrid
	if g == nil || g.Cursor >= len(v.page.Rows) {
		return nil
	}
	return v.plan(db.RowChange{Kind: db.ChangeDelete, DB: v.database, Table: v.table, Key: v.rowKey(g.Cursor)})
}

// plan asks the service for the SQL of a change; the result opens the confirmation.
func (v *Databases) plan(ch db.RowChange) tea.Cmd {
	a, ctx, profile := v.ctx.App, v.ctx.Ctx, v.profile
	return func() tea.Msg {
		var st *db.Statement
		err := v.call(func() (err error) {
			st, err = a.DB.PlanChange(ctx, profile, ch)
			return err
		})
		return dbPlanMsg{st: st, err: err}
	}
}

// confirmChange shows the SQL preview and applies the change on yes.
func (v *Databases) confirmChange(st *db.Statement) tea.Cmd {
	a, ctx, profile := v.ctx.App, v.ctx.Ctx, v.profile
	kind := string(st.Change.Kind)
	return ui.Msg(ui.ConfirmMsg{
		Question: fmt.Sprintf("Run this %s?", kind),
		Detail:   st.Preview + ";",
		OnYes: func() tea.Cmd {
			return func() tea.Msg {
				var res *db.ExecResult
				err := v.call(func() (err error) {
					res, err = a.DB.ApplyChange(ctx, profile, st)
					return err
				})
				text := ""
				if res != nil {
					switch {
					case kind == "insert" && res.LastInsertID > 0:
						text = fmt.Sprintf("Inserted 1 row (id %d).", res.LastInsertID)
					case kind == "insert":
						text = "Inserted 1 row."
					default:
						text = fmt.Sprintf("%d row(s) changed.", res.RowsAffected)
					}
				}
				return dbDoneMsg{text: text, err: err, reload: "rows"}
			}
		},
	})
}

//#region Forms

func (v *Databases) openCreateDB() tea.Cmd {
	if !v.caps.Databases {
		return ui.Err(apperr.Failed("This database engine cannot create databases here."))
	}
	name := ui.Text("name", "Name", "", "database name")
	name.Required = true
	v.form = ui.NewForm("Create a database",
		name,
		ui.Text("charset", "Charset", "", "empty = server default, e.g. utf8mb4"),
		ui.Text("collation", "Collation", "", "empty = server default"),
	)
	v.action = formCreateDB
	return nil
}

func (v *Databases) dropDB() tea.Cmd {
	name := v.selectedDB()
	if name == "" {
		return nil
	}
	if !v.caps.Databases {
		return ui.Err(apperr.Failed("This database engine cannot drop databases here."))
	}
	a, ctx, profile := v.ctx.App, v.ctx.Ctx, v.profile
	return ui.Msg(ui.InputMsg{
		Title:  "Drop database " + name,
		Prompt: "Type the name to confirm",
		OnDone: func(value string) tea.Cmd {
			if strings.TrimSpace(value) != name {
				return ui.Status("The name did not match, nothing was dropped.")
			}
			return func() tea.Msg {
				err := v.call(func() error { return a.DB.DropDatabase(ctx, profile, name) })
				return dbDoneMsg{text: "Dropped database " + name + ".", err: err, reload: "databases"}
			}
		},
	})
}

func (v *Databases) formKey(msg tea.KeyPressMsg) tea.Cmd {
	submit, cancel := v.form.Update(msg)
	switch {
	case cancel:
		v.form = nil
	case submit:
		if p := v.form.Validate(); p != "" {
			v.form.Err = p
			return nil
		}
		return v.submitForm()
	}
	return nil
}

func (v *Databases) submitForm() tea.Cmd {
	f, a, ctx, profile := v.form, v.ctx.App, v.ctx.Ctx, v.profile
	switch v.action {
	case formCreateDB:
		name := f.Value("name")
		opts := db.DatabaseOptions{Charset: f.Value("charset"), Collation: f.Value("collation")}
		v.form = nil
		return func() tea.Msg {
			err := v.call(func() error { return a.DB.CreateDatabase(ctx, profile, name, opts) })
			return dbDoneMsg{text: "Created database " + name + ".", err: err, reload: "databases"}
		}
	case formEditCell:
		col := v.page.Columns[v.editCol]
		val := db.Str(f.Value("value"))
		if f.On("null") {
			val = db.Null
		}
		ch := db.RowChange{Kind: db.ChangeUpdate, DB: v.database, Table: v.table, Key: v.rowKey(v.editRow), Values: map[string]db.Value{col: val}}
		v.form = nil
		return v.plan(ch)
	case formInsert:
		values := map[string]db.Value{}
		for _, fl := range f.Fields {
			switch text := fl.Input.Value(); text {
			case "":
			case "NULL":
				values[fl.Key] = db.Null
			default:
				values[fl.Key] = db.Str(text)
			}
		}
		ch := db.RowChange{Kind: db.ChangeInsert, DB: v.database, Table: v.table, Values: values}
		v.form = nil
		return v.plan(ch)
	case formDump:
		return v.runDump(f.Value("file"))
	case formImport:
		return v.runImport(f.Value("file"))
	case formCreateUser, formPasswd, formGrant, formRevoke:
		return v.submitUserForm()
	}
	v.form = nil
	return nil
}

//#endregion

// Render implements ui.View.
func (v *Databases) Render(width, height int) string {
	t := v.ctx.Theme
	if v.form != nil {
		v.form.Height = height
		return strings.Join(v.form.View(t, width), "\n")
	}
	if v.screen == scrSQL {
		return v.sql.render(v, width, height)
	}
	crumbs := []string{t.Title.Render("Databases")}
	add := func(s string) { crumbs = append(crumbs, t.Muted.Render("›"), s) }
	if v.profile != "" {
		add(t.Accent.Render(v.profile))
	}
	if v.screen >= scrTables && v.screen != scrUsers && v.database != "" {
		add(v.database)
	}
	if v.screen == scrRows {
		add(v.table)
	}
	if v.screen == scrUsers {
		add("users")
	}
	lines := []string{ui.Truncate(strings.Join(crumbs, " "), width)}
	status := ""
	switch {
	case v.loading:
		status = t.Muted.Render("loading...")
	case v.err != nil:
		status = t.Error.Render(ui.Truncate("✗ "+v.err.Error(), width))
	}
	lines = append(lines, status)
	room := max(1, height-len(lines))
	switch v.screen {
	case scrProfiles:
		lines = append(lines, v.gridOrEmpty(v.profGrid, len(v.profiles), "No database profiles. Add one with `webman db profile add`.", width, room)...)
	case scrDatabases:
		lines = append(lines, v.gridOrEmpty(v.dbGrid, len(v.visibleDBs()), "No databases.", width, room)...)
	case scrTables:
		lines = append(lines, v.gridOrEmpty(v.tblGrid, len(v.tables), "No tables in this database.", width, room)...)
	case scrRows:
		lines = append(lines, v.renderRows(width, room)...)
	case scrUsers:
		lines = append(lines, v.users.render(v, width, room)...)
	}
	return strings.Join(lines, "\n")
}

func (v *Databases) gridOrEmpty(g *ui.Grid, n int, empty string, width, height int) []string {
	if n == 0 {
		if v.loading || v.err != nil {
			return nil
		}
		return []string{v.ctx.Theme.Muted.Render(empty)}
	}
	return g.View(v.ctx.Theme, width, height)
}

// renderRows draws the info line and the row grid.
func (v *Databases) renderRows(width, height int) []string {
	t := v.ctx.Theme
	p := v.page
	if p == nil || v.rowGrid == nil {
		return nil
	}
	total := "?"
	if p.Total >= 0 {
		total = fmt.Sprint(p.Total)
	}
	info := fmt.Sprintf("rows %d-%d of %s", v.offset+min(1, len(p.Rows)), v.offset+len(p.Rows), total)
	if len(p.Key) > 0 {
		info += " · key " + strings.Join(p.Key, ",")
	} else {
		info += " · read-only (no key)"
	}
	if v.where != "" {
		info += " · where " + v.where
	}
	if v.sort.Column != "" {
		info += " · sorted by " + v.sort.Column
	}
	lines := []string{t.Muted.Render(ui.Truncate(info, width))}
	if len(p.Rows) == 0 {
		return append(lines, t.Muted.Render("No rows."))
	}
	return append(lines, v.rowGrid.View(t, width, height-1)...)
}

// Keys implements ui.View.
func (v *Databases) Keys() []key.Binding {
	k := dbKeys
	if v.form != nil {
		return nil
	}
	switch v.screen {
	case scrProfiles:
		return []key.Binding{k.Open, k.Refresh}
	case scrDatabases:
		keys := []key.Binding{k.Open, k.Back, k.SQL}
		if v.caps.Databases {
			keys = append(keys, k.New, k.Drop)
		}
		if v.caps.Users {
			keys = append(keys, k.Users)
		}
		if v.caps.Dump {
			keys = append(keys, k.Dump)
		}
		if v.caps.Import {
			keys = append(keys, k.Import)
		}
		return append(keys, k.System)
	case scrTables:
		keys := []key.Binding{k.Open, k.Back, k.SQL}
		if v.caps.Dump {
			keys = append(keys, k.Dump)
		}
		if v.caps.Import {
			keys = append(keys, k.Import)
		}
		return keys
	case scrRows:
		keys := []key.Binding{k.Back, k.Full, k.Sort, k.Filter, k.NextPage, k.PrevPage, k.SQL}
		if v.caps.RowEdit {
			keys = append(keys, k.Edit, k.Insert, k.Delete)
		}
		return keys
	case scrSQL:
		return []key.Binding{
			key.NewBinding(key.WithKeys("ctrl+r"), key.WithHelp("ctrl+r", "run")),
			key.NewBinding(key.WithKeys("ctrl+t"), key.WithHelp("ctrl+t", "editor/results")),
			k.Back,
		}
	}
	return v.users.keys(v)
}

// Commands implements ui.View.
func (v *Databases) Commands() []ui.Command {
	return []ui.Command{
		{Title: "Databases: open the SQL pane", Run: func() tea.Cmd {
			if v.profile == "" {
				return ui.Status("Pick a profile first.")
			}
			return v.openSQL(v.database)
		}},
		{Title: "Databases: manage users", Run: func() tea.Cmd {
			if v.profile == "" {
				return ui.Status("Pick a profile first.")
			}
			return v.openUsers()
		}},
		{Title: "Databases: refresh", Run: v.reloadCurrent},
	}
}

// Capturing implements ui.View.
func (v *Databases) Capturing() bool { return v.form != nil || v.screen == scrSQL }

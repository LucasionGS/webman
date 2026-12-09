package views

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// SQL_MAX_ROWS is the most rows the SQL pane keeps of one result.
const SQL_MAX_ROWS = 500

// Messages of the SQL pane.
type (
	dbSQLMsg struct {
		stmts   []string
		results []*db.QueryResult
		err     error // error of the statement after the last result
	}
	dbHistoryMsg struct {
		profile string
		items   []db.HistoryItem
	}
)

// sqlPane is the SQL editor with its history and the result grid.
type sqlPane struct {
	area     *ui.TextArea
	database string   // the database queries run in ("" = none)
	history  []string // newest first
	pos      int      // index into history while browsing; -1 = the draft
	draft    string
	grid     *ui.Grid
	note     string
	focusRes bool
	running  bool
}

func newSQLPane() *sqlPane { return &sqlPane{area: ui.NewTextArea(), pos: -1} }

// openSQL shows the SQL pane for a database.
func (v *Databases) openSQL(database string) tea.Cmd {
	if v.screen != scrSQL && v.screen != scrUsers {
		v.from = v.screen
	}
	v.screen = scrSQL
	p := v.sql
	p.database, p.focusRes, p.pos = database, false, -1
	a, profile := v.ctx.App, v.profile
	return func() tea.Msg {
		var items []db.HistoryItem
		_ = v.call(func() (err error) {
			items, err = a.DB.History(200)
			return err
		})
		return dbHistoryMsg{profile: profile, items: items}
	}
}

// setHistory keeps the successful statements of the profile, newest first and without repeats.
func (p *sqlPane) setHistory(profile string, items []db.HistoryItem) {
	p.history = nil
	seen := map[string]bool{}
	for _, it := range items {
		if it.Profile == profile && !seen[it.SQL] {
			seen[it.SQL] = true
			p.history = append(p.history, it.SQL)
		}
	}
}

// remember puts a statement text at the front of the history.
func (p *sqlPane) remember(sql string) {
	for i, h := range p.history {
		if h == sql {
			p.history = append(p.history[:i], p.history[i+1:]...)
			break
		}
	}
	p.history = append([]string{sql}, p.history...)
	p.pos = -1
}

// key handles a key press on the SQL screen.
func (p *sqlPane) key(v *Databases, msg tea.KeyPressMsg) tea.Cmd {
	s := msg.String()
	switch s {
	case "ctrl+r", "ctrl+enter":
		return p.run(v)
	case "ctrl+t":
		p.focusRes = !p.focusRes && p.grid != nil
		return nil
	case "esc":
		if p.focusRes {
			p.focusRes = false
			return nil
		}
		v.back()
		return v.reloadCurrent()
	}
	if p.focusRes {
		g := p.grid
		switch s {
		case "up", "k":
			g.Move(-1)
		case "down", "j":
			g.Move(1)
		case "left", "h":
			g.MoveCol(-1)
		case "right", "l":
			g.MoveCol(1)
		case "pgup":
			g.Move(-10)
		case "pgdown":
			g.Move(10)
		case "enter":
			if g.Cursor < len(g.Rows) && g.ColCursor < len(g.Rows[g.Cursor]) {
				return ui.Msg(ui.InfoMsg{Title: g.Cols[g.ColCursor].Title, Text: g.Rows[g.Cursor][g.ColCursor]})
			}
		}
		return nil
	}
	switch {
	case s == "up" && p.area.AtTop() && p.pos+1 < len(p.history):
		if p.pos == -1 {
			p.draft = p.area.Value()
		}
		p.pos++
		p.area.SetValue(p.history[p.pos])
	case s == "down" && p.area.AtBottom() && p.pos >= 0:
		p.pos--
		if p.pos == -1 {
			p.area.SetValue(p.draft)
		} else {
			p.area.SetValue(p.history[p.pos])
		}
	default:
		p.area.Update(msg)
	}
	return nil
}

// run splits the text into statements, asks before destructive ones and executes them.
func (p *sqlPane) run(v *Databases) tea.Cmd {
	if p.running {
		return nil
	}
	text := strings.TrimSpace(p.area.Value())
	if text == "" {
		return ui.Status("Type an SQL statement first.")
	}
	a := v.ctx.App
	var stmts []string
	var reasons []string
	err := v.call(func() (err error) {
		if stmts, err = a.DB.Statements(v.profile, text); err != nil {
			return err
		}
		reasons, err = a.DB.Destructive(v.profile, text)
		return err
	})
	if err != nil {
		return ui.Err(err)
	}
	if len(stmts) == 0 {
		return ui.Status("No SQL statement found.")
	}
	var flagged []string
	for i, r := range reasons {
		if r != "" && i < len(stmts) {
			flagged = append(flagged, fmt.Sprintf("%s: %s", r, firstLine(stmts[i])))
		}
	}
	start := func() tea.Cmd { return p.exec(v, text, stmts) }
	if len(flagged) == 0 {
		return start()
	}
	return ui.Msg(ui.ConfirmMsg{
		Question: "This SQL is destructive. Run it?",
		Detail:   strings.Join(flagged, "\n"),
		OnYes:    start,
	})
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " ..."
	}
	return s
}

// exec runs the statements one after another and stops at the first failure.
func (p *sqlPane) exec(v *Databases, text string, stmts []string) tea.Cmd {
	p.running = true
	a, ctx, profile, database := v.ctx.App, v.ctx.Ctx, v.profile, p.database
	p.remember(text)
	return func() tea.Msg {
		out := dbSQLMsg{stmts: stmts}
		for _, st := range stmts {
			var res *db.QueryResult
			err := v.call(func() (err error) {
				res, err = a.DB.Query(ctx, profile, database, st, SQL_MAX_ROWS)
				return err
			})
			if err != nil {
				out.err = err
				break
			}
			out.results = append(out.results, res)
		}
		return out
	}
}

// onResult shows the outcome of a run.
func (p *sqlPane) onResult(v *Databases, msg dbSQLMsg) tea.Cmd {
	p.running = false
	p.grid, p.focusRes = nil, false
	p.note = ""
	var last *db.QueryResult
	var affected int64
	for _, r := range msg.results {
		if len(r.Columns) > 0 {
			last = r
		}
		affected += r.RowsAffected
	}
	if last != nil {
		p.setGrid(last)
	}
	n := len(msg.stmts)
	switch {
	case last != nil:
		p.note = fmt.Sprintf("%d row(s) in %s", len(last.Rows), ms(last.Duration.Seconds()))
		if last.Truncated {
			p.note += fmt.Sprintf(" (only the first %d are kept)", SQL_MAX_ROWS)
		}
		if n > 1 {
			p.note += fmt.Sprintf(" · last result set of %d statements", n)
		}
	case len(msg.results) > 0:
		p.note = fmt.Sprintf("OK, %d row(s) affected", affected)
		if lr := msg.results[len(msg.results)-1]; lr.LastInsertID > 0 {
			p.note += fmt.Sprintf(", last insert id %d", lr.LastInsertID)
		}
		if n > 1 {
			p.note += fmt.Sprintf(" (%d statements)", len(msg.results))
		}
	}
	if msg.err != nil {
		p.note = strings.TrimPrefix(strings.TrimSpace(p.note+fmt.Sprintf(" · statement %d of %d failed", len(msg.results)+1, n)), "· ")
		return ui.Err(msg.err)
	}
	return nil
}

func (p *sqlPane) setGrid(res *db.QueryResult) {
	cols := make([]ui.GridCol, len(res.Columns))
	for i, c := range res.Columns {
		cols[i] = ui.GridCol{Title: c, Min: 4, Max: 40}
	}
	g := ui.NewGrid(cols...)
	g.ColCursor = 0
	rows := make([][]string, len(res.Rows))
	for i, r := range res.Rows {
		rows[i] = make([]string, len(r))
		for j, val := range r {
			rows[i][j] = dbCell(val)
		}
	}
	g.SetRows(rows)
	p.grid = g
}

// render draws the editor above the results.
func (p *sqlPane) render(v *Databases, width, height int) string {
	t := v.ctx.Theme
	where := v.profile
	if p.database != "" {
		where += "/" + p.database
	}
	edH := max(3, min(8, height/3))
	lines := []string{
		t.Title.Render("SQL") + t.Muted.Render("  "+where),
		t.Muted.Render(ui.Truncate("ctrl+r run · ctrl+t editor/results · ↑↓ history · esc back", width)),
	}
	lines = append(lines, p.area.View(width, edH, !p.focusRes)...)
	lines = append(lines, t.Muted.Render(strings.Repeat("─", max(1, width))))
	switch {
	case p.running:
		lines = append(lines, t.Muted.Render("running..."))
	case p.note != "":
		lines = append(lines, ui.Truncate(t.Accent.Render(p.note), width))
	}
	if p.grid != nil {
		lines = append(lines, p.grid.View(t, width, max(2, height-len(lines)))...)
	}
	return strings.Join(lines, "\n")
}

package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/go-sql-driver/mysql"
)

// exactCountLimit: tables with more estimated rows get RowPage.Total -1 instead of a COUNT(*).
const exactCountLimit = 1_000_000

// systemDatabases are hidden from listings and can't be dropped.
var systemDatabases = []string{"information_schema", "mysql", "performance_schema", "sys"}

// Conn is an open MariaDB/MySQL connection.
type Conn struct {
	db      *sql.DB
	profile db.Profile
	ep      *endpoint

	mariadb            bool // the server is MariaDB (else MySQL)
	version            string
	noBackslashEscapes bool // sql_mode has NO_BACKSLASH_ESCAPES

	// Query runs on one dedicated session so USE, SET and transactions carry over between calls
	sessMu  sync.Mutex
	session *sql.Conn
}

var _ db.Conn = (*Conn)(nil)

// loadSession reads the server flavour and the sql_mode once after connecting.
func (c *Conn) loadSession(ctx context.Context) error {
	var mode string
	if err := c.db.QueryRowContext(ctx, "SELECT VERSION(), @@SESSION.sql_mode").Scan(&c.version, &mode); err != nil {
		return wrap(err, "Failed to read the server version")
	}
	c.mariadb = strings.Contains(strings.ToLower(c.version), "mariadb")
	c.noBackslashEscapes = strings.Contains(strings.ToUpper(mode), "NO_BACKSLASH_ESCAPES")
	return nil
}

// str quotes a string literal for this session's sql_mode.
func (c *Conn) str(s string) string { return quoteString(s, c.noBackslashEscapes) }

// account renders 'user'@'host'.
func (c *Conn) account(u db.User) (string, error) {
	if err := validName("user", u.Name, 80); err != nil {
		return "", err
	}
	if u.Host == "" {
		u.Host = "%"
	}
	return c.str(u.Name) + "@" + c.str(u.Host), nil
}

// Close implements db.Conn.
func (c *Conn) Close() error {
	c.sessMu.Lock()
	if c.session != nil {
		_ = c.session.Close()
		c.session = nil
	}
	c.sessMu.Unlock()
	return c.db.Close()
}

// Server implements db.Conn (SELECT VERSION(), CURRENT_USER()).
func (c *Conn) Server(ctx context.Context) (*db.ServerInfo, error) {
	var version, user string
	if err := c.db.QueryRowContext(ctx, "SELECT VERSION(), CURRENT_USER()").Scan(&version, &user); err != nil {
		return nil, wrap(err, "Failed to read the server version")
	}
	info := &db.ServerInfo{Engine: Name, Product: "MySQL", Version: version, User: user}
	if v, _, ok := strings.Cut(version, "-MariaDB"); ok {
		info.Product, info.Version = "MariaDB", v
	}
	return info, nil
}

// database returns name, or the profile's default database, or a BadArgs error.
func (c *Conn) database(name string) (string, error) {
	if name != "" {
		return name, nil
	}
	if c.profile.Database != "" {
		return c.profile.Database, nil
	}
	return "", apperr.BadArg("No database given, and profile %q has no default database.", c.profile.Name).WithUsage()
}

// wrap turns a driver error into an apperr with a readable message (prefix + server message).
func wrap(err error, prefix string, args ...any) error {
	if err == nil {
		return nil
	}
	if ae := apperr.As(err); ae != nil {
		return err
	}
	msg := fmt.Sprintf(prefix, args...)
	if errors.Is(err, context.Canceled) {
		return apperr.Wrap(apperr.General, err, "%s: canceled.", msg)
	}
	var me *mysql.MySQLError
	if !errors.As(err, &me) {
		return apperr.Wrap(apperr.General, err, "%s: %v.", msg, err)
	}
	text := strings.TrimSuffix(me.Message, ".")
	switch me.Number {
	case 1049, 1146, 1054, 1064, 1007, 1008, 1396, 1141, 1147, 1149, 1051, 1109, 1792:
		// unknown db/table/column, syntax, exists/doesn't exist, no such grant, read-only transaction
		return apperr.Wrap(apperr.BadArgs, err, "%s: %s.", msg, text)
	case 1044, 1045, 1142, 1143, 1227, 1370, 1410:
		return apperr.Wrap(apperr.General, err, "%s: %s.", msg, text).
			WithHint("The profile's database user lacks the privilege. Use a profile with more rights (`--profile`).")
	}
	return apperr.Wrap(apperr.General, err, "%s: %s (error %d).", msg, text, me.Number)
}

//#region Browse

// Databases implements db.Conn (information_schema.SCHEMATA + TABLES sizes).
func (c *Conn) Databases(ctx context.Context) ([]db.Database, error) {
	rows, err := c.db.QueryContext(ctx, `
		SELECT s.SCHEMA_NAME, COUNT(t.TABLE_NAME), COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0)
		FROM information_schema.SCHEMATA s
		LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
		GROUP BY s.SCHEMA_NAME
		ORDER BY s.SCHEMA_NAME`)
	if err != nil {
		return nil, wrap(err, "Failed to list databases")
	}
	defer rows.Close()
	var out []db.Database
	for rows.Next() {
		var d db.Database
		if err := rows.Scan(&d.Name, &d.Tables, &d.SizeBytes); err != nil {
			return nil, wrap(err, "Failed to list databases")
		}
		d.System = slices.Contains(systemDatabases, strings.ToLower(d.Name))
		out = append(out, d)
	}
	return out, wrap(rows.Err(), "Failed to list databases")
}

// requireDatabase returns a BadArgs error when database doesn't exist.
func (c *Conn) requireDatabase(ctx context.Context, database string) error {
	var n int
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?", database).Scan(&n); err != nil {
		return wrap(err, "Failed to look up database %s", database)
	}
	if n == 0 {
		return apperr.BadArg("Database %q does not exist.", database).WithHint("List databases with `webman db list`.")
	}
	return nil
}

// Tables implements db.Conn.
func (c *Conn) Tables(ctx context.Context, database string) ([]db.Table, error) {
	database, err := c.database(database)
	if err != nil {
		return nil, err
	}
	if err := c.requireDatabase(ctx, database); err != nil {
		return nil, err
	}
	keyed := map[string]bool{}
	krows, err := c.db.QueryContext(ctx, `
		SELECT TABLE_NAME FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = ? AND NON_UNIQUE = 0
		GROUP BY TABLE_NAME, INDEX_NAME
		HAVING SUM(NULLABLE = 'YES') = 0`, database)
	if err != nil {
		return nil, wrap(err, "Failed to list keys in %s", database)
	}
	for krows.Next() {
		var name string
		if err := krows.Scan(&name); err != nil {
			krows.Close()
			return nil, wrap(err, "Failed to list keys in %s", database)
		}
		keyed[name] = true
	}
	krows.Close()

	rows, err := c.db.QueryContext(ctx, `
		SELECT TABLE_NAME, TABLE_TYPE, COALESCE(ENGINE, ''), COALESCE(TABLE_ROWS, 0),
			COALESCE(DATA_LENGTH, 0) + COALESCE(INDEX_LENGTH, 0), COALESCE(TABLE_COLLATION, '')
		FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ?
		ORDER BY TABLE_NAME`, database)
	if err != nil {
		return nil, wrap(err, "Failed to list tables in %s", database)
	}
	defer rows.Close()
	var out []db.Table
	for rows.Next() {
		var t db.Table
		var kind string
		if err := rows.Scan(&t.Name, &kind, &t.Engine, &t.Rows, &t.SizeBytes, &t.Collation); err != nil {
			return nil, wrap(err, "Failed to list tables in %s", database)
		}
		t.Kind = "table"
		if strings.Contains(kind, "VIEW") {
			t.Kind = "view"
		}
		t.HasKey = keyed[t.Name] && t.Kind == "table"
		out = append(out, t)
	}
	return out, wrap(rows.Err(), "Failed to list tables in %s", database)
}

// Describe implements db.Conn (information_schema.COLUMNS + STATISTICS + SHOW CREATE TABLE).
func (c *Conn) Describe(ctx context.Context, database, table string) (*db.TableSchema, error) {
	database, err := c.database(database)
	if err != nil {
		return nil, err
	}
	s := &db.TableSchema{DB: database, Table: table, PrimaryKey: []string{}, UniqueKeys: [][]string{}}
	rows, err := c.db.QueryContext(ctx, `
		SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, COLUMN_KEY, EXTRA, COLUMN_COMMENT
		FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		ORDER BY ORDINAL_POSITION`, database, table)
	if err != nil {
		return nil, wrap(err, "Failed to describe %s.%s", database, table)
	}
	notNull := map[string]bool{}
	for rows.Next() {
		var col db.Column
		var nullable string
		var def sql.NullString
		if err := rows.Scan(&col.Name, &col.Type, &nullable, &def, &col.Key, &col.Extra, &col.Comment); err != nil {
			rows.Close()
			return nil, wrap(err, "Failed to describe %s.%s", database, table)
		}
		col.Nullable = nullable == "YES"
		notNull[col.Name] = !col.Nullable
		// MariaDB reports an implicit or explicit NULL default as the text NULL; both mean "no default"
		if def.Valid && !(c.mariadb && def.String == "NULL") {
			col.Default = &def.String
		}
		s.Columns = append(s.Columns, col)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrap(err, "Failed to describe %s.%s", database, table)
	}
	if len(s.Columns) == 0 {
		if err := c.requireDatabase(ctx, database); err != nil {
			return nil, err
		}
		return nil, apperr.BadArg("Table %q does not exist in database %q.", table, database).
			WithHint("List tables with `webman db tables %s`.", database)
	}

	var isView bool
	if err := c.db.QueryRowContext(ctx, "SELECT TABLE_TYPE LIKE '%VIEW%' FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?", database, table).Scan(&isView); err != nil {
		return nil, wrap(err, "Failed to describe %s.%s", database, table)
	}
	if !isView {
		if err := c.loadIndexes(ctx, s, notNull); err != nil {
			return nil, err
		}
	}

	// SHOW CREATE TABLE returns (name, sql) for tables and four columns for views
	crows, err := c.db.QueryContext(ctx, "SHOW CREATE TABLE "+quoteTable(database, table))
	if err != nil {
		return nil, wrap(err, "Failed to read the definition of %s.%s", database, table)
	}
	defer crows.Close()
	if crows.Next() {
		cols, _ := crows.Columns()
		vals := make([]sql.RawBytes, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := crows.Scan(ptrs...); err == nil && len(vals) > 1 {
			s.CreateSQL = string(vals[1])
		}
	}
	return s, wrap(crows.Err(), "Failed to read the definition of %s.%s", database, table)
}

// loadIndexes fills Indexes, PrimaryKey and the NOT NULL UniqueKeys.
func (c *Conn) loadIndexes(ctx context.Context, s *db.TableSchema, notNull map[string]bool) error {
	rows, err := c.db.QueryContext(ctx, `
		SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		ORDER BY INDEX_NAME = 'PRIMARY' DESC, INDEX_NAME, SEQ_IN_INDEX`, s.DB, s.Table)
	if err != nil {
		return wrap(err, "Failed to list indexes of %s.%s", s.DB, s.Table)
	}
	defer rows.Close()
	for rows.Next() {
		var name, col string
		var nonUnique int
		if err := rows.Scan(&name, &nonUnique, &col); err != nil {
			return wrap(err, "Failed to list indexes of %s.%s", s.DB, s.Table)
		}
		n := len(s.Indexes)
		if n == 0 || s.Indexes[n-1].Name != name {
			s.Indexes = append(s.Indexes, db.Index{Name: name, Unique: nonUnique == 0, Primary: name == "PRIMARY"})
			n++
		}
		s.Indexes[n-1].Columns = append(s.Indexes[n-1].Columns, col)
	}
	if err := rows.Err(); err != nil {
		return wrap(err, "Failed to list indexes of %s.%s", s.DB, s.Table)
	}
	for _, ix := range s.Indexes {
		switch {
		case ix.Primary:
			s.PrimaryKey = ix.Columns
		case ix.Unique && !slices.ContainsFunc(ix.Columns, func(col string) bool { return !notNull[col] }):
			s.UniqueKeys = append(s.UniqueKeys, ix.Columns)
		}
	}
	return nil
}

// isTextType reports whether a column type holds text that a substring search can match.
func isTextType(t string) bool {
	t = strings.ToLower(t)
	for _, p := range []string{"char", "varchar", "tinytext", "text", "mediumtext", "longtext", "enum", "set", "json"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// checkCondition makes sure a raw WHERE expression can't escape its parentheses or chain statements.
func checkCondition(where string) error {
	depth := 0
	for _, tok := range db.Tokens(where, Engine{}.Syntax()) {
		switch tok {
		case "(":
			depth++
		case ")":
			depth--
			if depth < 0 {
				return apperr.BadArg("The --where condition has an unmatched closing parenthesis.").WithUsage()
			}
		case ";":
			return apperr.BadArg("The --where condition can't contain a semicolon outside a string; it must be one SQL expression.").WithUsage()
		}
	}
	if depth != 0 {
		return apperr.BadArg("The --where condition has an unclosed parenthesis.").WithUsage()
	}
	return nil
}

// Rows implements db.Conn. It runs in a READ ONLY transaction, so a raw Where
// condition can read but never write; the condition is wrapped in its own
// parentheses and lines, and must be one balanced expression.
func (c *Conn) Rows(ctx context.Context, q db.RowsQuery) (*db.RowPage, error) {
	database, err := c.database(q.DB)
	if err != nil {
		return nil, err
	}
	schema, err := c.Describe(ctx, database, q.Table)
	if err != nil {
		return nil, err
	}
	colNames := make([]string, len(schema.Columns))
	quoted := make([]string, len(schema.Columns))
	for i, col := range schema.Columns {
		colNames[i] = col.Name
		quoted[i] = quoteIdent(col.Name)
	}

	// WHERE: the user's condition and the search
	var conds []string
	var args []any
	if strings.TrimSpace(q.Where) != "" {
		if err := checkCondition(q.Where); err != nil {
			return nil, err
		}
		conds = append(conds, "(\n"+q.Where+"\n)")
	}
	if q.Search != "" {
		pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q.Search) + "%"
		var ors []string
		for _, col := range schema.Columns {
			if isTextType(col.Type) {
				ors = append(ors, quoteIdent(col.Name)+" LIKE ?")
				args = append(args, pattern)
			}
		}
		if len(ors) == 0 {
			ors = []string{"FALSE"}
		}
		conds = append(conds, "("+strings.Join(ors, " OR ")+")")
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	// ORDER BY: requested columns, else key order
	var order []string
	for _, srt := range q.Sort {
		if !slices.Contains(colNames, srt.Column) {
			return nil, apperr.BadArg("Can't sort by %q: table %s has no such column.", srt.Column, q.Table).
				WithHint("Columns: %s.", strings.Join(colNames, ", "))
		}
		dir := " ASC"
		if srt.Desc {
			dir = " DESC"
		}
		order = append(order, quoteIdent(srt.Column)+dir)
	}
	if len(order) == 0 {
		for _, k := range schema.RowKey() {
			order = append(order, quoteIdent(k)+" ASC")
		}
	}
	orderBy := ""
	if len(order) > 0 {
		orderBy = " ORDER BY " + strings.Join(order, ", ")
	}
	from := " FROM " + quoteTable(database, q.Table)

	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, wrap(err, "Failed to start a read-only transaction")
	}
	defer tx.Rollback() //nolint:errcheck // read-only; nothing to keep
	// Unqualified table names in the condition resolve in this database
	if _, err := tx.ExecContext(ctx, "USE "+quoteIdent(database)); err != nil {
		return nil, wrap(err, "Failed to use database %s", database)
	}

	page := &db.RowPage{Columns: colNames, Rows: [][]db.Value{}, Key: schema.RowKey(), Offset: q.Offset, Limit: q.Limit, Total: -1}
	if page.Key == nil {
		page.Key = []string{}
	}
	rowsSQL := "SELECT " + strings.Join(quoted, ", ") + from + where + orderBy + " LIMIT ? OFFSET ?"
	rows, err := tx.QueryContext(ctx, rowsSQL, append(slices.Clone(args), q.Limit, q.Offset)...)
	if err != nil {
		return nil, wrap(err, "Failed to read rows of %s.%s", database, q.Table)
	}
	page.Rows, _, err = scanRows(rows, 0)
	if err != nil {
		return nil, wrap(err, "Failed to read rows of %s.%s", database, q.Table)
	}

	var estimate int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(TABLE_ROWS, 0) FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?", database, q.Table).Scan(&estimate); err != nil {
		return nil, wrap(err, "Failed to count rows of %s.%s", database, q.Table)
	}
	if estimate <= exactCountLimit {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*)"+from+where, args...).Scan(&page.Total); err != nil {
			return nil, wrap(err, "Failed to count rows of %s.%s", database, q.Table)
		}
	}
	return page, nil
}

// scanRows reads up to max rows (0 = all) as db.Values and closes rows. truncated is set when more rows were left.
func scanRows(rows *sql.Rows, max int) (out [][]db.Value, truncated bool, err error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, false, err
	}
	out = [][]db.Value{}
	raw := make([]sql.RawBytes, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	for rows.Next() {
		if max > 0 && len(out) >= max {
			truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, false, err
		}
		row := make([]db.Value, len(cols))
		for i, b := range raw {
			row[i] = cellValue(b, b == nil)
		}
		out = append(out, row)
	}
	return out, truncated, rows.Err()
}

// rowKeywords start statements that return a result set.
var rowKeywords = []string{"SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "WITH", "VALUES", "TABLE", "CALL", "HELP", "ANALYZE", "CHECK", "CHECKSUM", "OPTIMIZE", "REPAIR", "("}

// sessionConn returns the dedicated query session, opening it on first use. Callers hold sessMu.
func (c *Conn) sessionConn(ctx context.Context) (*sql.Conn, error) {
	if c.session != nil {
		return c.session, nil
	}
	s, err := c.db.Conn(ctx)
	if err != nil {
		return nil, wrap(err, "Failed to open a database session")
	}
	c.session = s
	return s, nil
}

// Query implements db.Conn. It runs on a dedicated session, so session state
// (USE, SET, user variables, transactions) carries over to the next Query.
func (c *Conn) Query(ctx context.Context, database, query string, maxRows int) (*db.QueryResult, error) {
	c.sessMu.Lock()
	defer c.sessMu.Unlock()
	sess, err := c.sessionConn(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.query(ctx, sess, database, query, maxRows)
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, mysql.ErrInvalidConn) {
		_ = sess.Close()
		c.session = nil
	}
	return res, err
}

func (c *Conn) query(ctx context.Context, sess *sql.Conn, database, query string, maxRows int) (*db.QueryResult, error) {
	if database != "" {
		if _, err := sess.ExecContext(ctx, "USE "+quoteIdent(database)); err != nil {
			return nil, wrap(err, "Failed to use database %s", database)
		}
	}
	res := &db.QueryResult{Columns: []string{}, Rows: [][]db.Value{}}
	start := time.Now()
	if slices.Contains(rowKeywords, db.LeadingKeyword(query, Engine{}.Syntax())) {
		rows, err := sess.QueryContext(ctx, query)
		if err != nil {
			return nil, wrap(err, "Query failed")
		}
		if res.Columns, err = rows.Columns(); err != nil {
			rows.Close()
			return nil, wrap(err, "Query failed")
		}
		if res.Rows, res.Truncated, err = scanRows(rows, maxRows); err != nil {
			return nil, wrap(err, "Query failed")
		}
	} else {
		r, err := sess.ExecContext(ctx, query)
		if err != nil {
			return nil, wrap(err, "Statement failed")
		}
		res.RowsAffected, _ = r.RowsAffected()
		res.LastInsertID, _ = r.LastInsertId()
	}
	res.Duration = time.Since(start)
	return res, nil
}

//#endregion

//#region Row editing

// PlanChange implements db.Conn: `UPDATE t SET a=? WHERE k=? LIMIT 1`,
// `INSERT INTO t (a) VALUES (?)`, `DELETE FROM t WHERE k=? LIMIT 1`, with
// backtick quoting (see quoteIdent) and a literal Preview (see quoteLiteral).
func (c *Conn) PlanChange(ctx context.Context, ch db.RowChange) (*db.Statement, error) {
	database, err := c.database(ch.DB)
	if err != nil {
		return nil, err
	}
	ch.DB = database
	schema, err := c.Describe(ctx, database, ch.Table)
	if err != nil {
		return nil, err
	}
	return planChange(schema, ch)
}

// Exec implements db.Conn: runs the statement in a transaction and commits
// only when exactly one row was affected (matched, for updates).
func (c *Conn) Exec(ctx context.Context, s *db.Statement) (*db.ExecResult, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, wrap(err, "Failed to start a transaction")
	}
	r, err := tx.ExecContext(ctx, s.SQL, s.Args...)
	if err != nil {
		_ = tx.Rollback()
		return nil, wrap(err, "The %s failed, and nothing was written", s.Change.Kind)
	}
	n, err := r.RowsAffected()
	if err != nil {
		_ = tx.Rollback()
		return nil, wrap(err, "The %s failed, and nothing was written", s.Change.Kind)
	}
	if n != 1 {
		_ = tx.Rollback()
		if n == 0 {
			return nil, apperr.Failed("No row matched the key, so the %s was rolled back and nothing was written.", s.Change.Kind).
				WithHint("The row may have been changed or deleted since it was shown. Reload it and try again.")
		}
		return nil, apperr.Failed("The %s would have changed %d rows, so it was rolled back.", s.Change.Kind, n)
	}
	id, _ := r.LastInsertId()
	if err := tx.Commit(); err != nil {
		return nil, wrap(err, "Failed to commit the %s", s.Change.Kind)
	}
	return &db.ExecResult{RowsAffected: n, LastInsertID: id}, nil
}

//#endregion

//#region Admin

// CreateDatabase implements db.Conn.
func (c *Conn) CreateDatabase(ctx context.Context, name string, opts db.DatabaseOptions) error {
	if err := validName("database", name, 64); err != nil {
		return err
	}
	charset, collation := opts.Charset, opts.Collation
	if charset == "" && collation == "" {
		charset, collation = "utf8mb4", "utf8mb4_unicode_ci"
	}
	q := "CREATE DATABASE " + quoteIdent(name)
	if charset != "" {
		if !isWord(charset) {
			return apperr.BadArg("Invalid charset %q.", charset)
		}
		q += " CHARACTER SET " + charset
	}
	if collation != "" {
		if !isWord(collation) {
			return apperr.BadArg("Invalid collation %q.", collation)
		}
		q += " COLLATE " + collation
	}
	if _, err := c.db.ExecContext(ctx, q); err != nil {
		return wrap(err, "Failed to create database %s", name)
	}
	return nil
}

// DropDatabase implements db.Conn.
func (c *Conn) DropDatabase(ctx context.Context, name string) error {
	if err := validName("database", name, 64); err != nil {
		return err
	}
	if _, err := c.db.ExecContext(ctx, "DROP DATABASE "+quoteIdent(name)); err != nil {
		return wrap(err, "Failed to drop database %s", name)
	}
	return nil
}

// Users implements db.Conn (mysql.user; MariaDB roles are left out).
func (c *Conn) Users(ctx context.Context) ([]db.User, error) {
	q := "SELECT User, Host FROM mysql.user ORDER BY User, Host"
	if c.mariadb {
		q = "SELECT User, Host FROM mysql.user WHERE is_role <> 'Y' ORDER BY User, Host"
	}
	rows, err := c.db.QueryContext(ctx, q)
	if err != nil {
		return nil, wrap(err, "Failed to list users")
	}
	defer rows.Close()
	var out []db.User
	for rows.Next() {
		var u db.User
		if err := rows.Scan(&u.Name, &u.Host); err != nil {
			return nil, wrap(err, "Failed to list users")
		}
		out = append(out, u)
	}
	return out, wrap(rows.Err(), "Failed to list users")
}

// exec runs an account statement built from quoted literals.
func (c *Conn) exec(ctx context.Context, q, what string, args ...any) error {
	if _, err := c.db.ExecContext(ctx, q); err != nil {
		return wrap(err, what, args...)
	}
	return nil
}

// CreateUser implements db.Conn.
func (c *Conn) CreateUser(ctx context.Context, u db.User, password string) error {
	acct, err := c.account(u)
	if err != nil {
		return err
	}
	return c.exec(ctx, "CREATE USER "+acct+" IDENTIFIED BY "+c.str(password), "Failed to create user %s", acct)
}

// DropUser implements db.Conn.
func (c *Conn) DropUser(ctx context.Context, u db.User) error {
	acct, err := c.account(u)
	if err != nil {
		return err
	}
	return c.exec(ctx, "DROP USER "+acct, "Failed to drop user %s", acct)
}

// SetPassword implements db.Conn (ALTER USER ... IDENTIFIED BY).
func (c *Conn) SetPassword(ctx context.Context, u db.User, password string) error {
	acct, err := c.account(u)
	if err != nil {
		return err
	}
	return c.exec(ctx, "ALTER USER "+acct+" IDENTIFIED BY "+c.str(password), "Failed to set the password of %s", acct)
}

// Grants implements db.Conn (SHOW GRANTS FOR).
func (c *Conn) Grants(ctx context.Context, u db.User) ([]string, error) {
	acct, err := c.account(u)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, "SHOW GRANTS FOR "+acct)
	if err != nil {
		return nil, wrap(err, "Failed to list grants of %s", acct)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, wrap(err, "Failed to list grants of %s", acct)
		}
		out = append(out, line)
	}
	return out, wrap(rows.Err(), "Failed to list grants of %s", acct)
}

// Grant implements db.Conn. Privileges are checked against Capabilities.Privileges (never interpolated raw).
func (c *Conn) Grant(ctx context.Context, g db.GrantSpec) error {
	acct, privs, target, err := c.grantParts(g)
	if err != nil {
		return err
	}
	return c.exec(ctx, "GRANT "+privs+" ON "+target+" TO "+acct, "Failed to grant %s on %s to %s", privs, target, acct)
}

// Revoke implements db.Conn.
func (c *Conn) Revoke(ctx context.Context, g db.GrantSpec) error {
	acct, privs, target, err := c.grantParts(g)
	if err != nil {
		return err
	}
	return c.exec(ctx, "REVOKE "+privs+" ON "+target+" FROM "+acct, "Failed to revoke %s on %s from %s", privs, target, acct)
}

func (c *Conn) grantParts(g db.GrantSpec) (acct, privs, target string, err error) {
	if acct, err = c.account(g.User); err != nil {
		return
	}
	if privs, err = normalizePrivileges(g.Privileges); err != nil {
		return
	}
	if g.Database != "*" {
		if err = validName("database", g.Database, 64); err != nil {
			return
		}
	}
	target = grantTarget(g.Database)
	return
}

//#endregion

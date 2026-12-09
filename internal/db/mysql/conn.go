package mysql

import (
	"context"
	"io"

	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/progress"
)

// Close implements db.Conn.
func (c *Conn) Close() error { return c.db.Close() }

// Server implements db.Conn (SELECT VERSION(), CURRENT_USER()).
func (c *Conn) Server(ctx context.Context) (*db.ServerInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

//#region Browse

// Databases implements db.Conn (information_schema.SCHEMATA + TABLES sizes).
func (c *Conn) Databases(ctx context.Context) ([]db.Database, error) {
	// TODO(builder)
	panic("not implemented")
}

// Tables implements db.Conn.
func (c *Conn) Tables(ctx context.Context, database string) ([]db.Table, error) {
	// TODO(builder)
	panic("not implemented")
}

// Describe implements db.Conn (information_schema.COLUMNS + STATISTICS + SHOW CREATE TABLE).
func (c *Conn) Describe(ctx context.Context, database, table string) (*db.TableSchema, error) {
	// TODO(builder)
	panic("not implemented")
}

// Rows implements db.Conn.
func (c *Conn) Rows(ctx context.Context, q db.RowsQuery) (*db.RowPage, error) {
	// TODO(builder)
	panic("not implemented")
}

// Query implements db.Conn.
func (c *Conn) Query(ctx context.Context, database, sql string, maxRows int) (*db.QueryResult, error) {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Row editing

// PlanChange implements db.Conn: `UPDATE t SET a=? WHERE k=? LIMIT 1`,
// `INSERT INTO t (a) VALUES (?)`, `DELETE FROM t WHERE k=? LIMIT 1`, with
// backtick quoting (see quoteIdent) and a literal Preview (see quoteLiteral).
func (c *Conn) PlanChange(ctx context.Context, ch db.RowChange) (*db.Statement, error) {
	// TODO(builder)
	panic("not implemented")
}

// Exec implements db.Conn (BEGIN; exec; rollback if RowsAffected > 1; COMMIT).
func (c *Conn) Exec(ctx context.Context, s *db.Statement) (*db.ExecResult, error) {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Admin

// CreateDatabase implements db.Conn.
func (c *Conn) CreateDatabase(ctx context.Context, name string, opts db.DatabaseOptions) error {
	// TODO(builder)
	panic("not implemented")
}

// DropDatabase implements db.Conn.
func (c *Conn) DropDatabase(ctx context.Context, name string) error {
	// TODO(builder)
	panic("not implemented")
}

// Users implements db.Conn (mysql.user).
func (c *Conn) Users(ctx context.Context) ([]db.User, error) {
	// TODO(builder)
	panic("not implemented")
}

// CreateUser implements db.Conn.
func (c *Conn) CreateUser(ctx context.Context, u db.User, password string) error {
	// TODO(builder)
	panic("not implemented")
}

// DropUser implements db.Conn.
func (c *Conn) DropUser(ctx context.Context, u db.User) error {
	// TODO(builder)
	panic("not implemented")
}

// SetPassword implements db.Conn (ALTER USER ... IDENTIFIED BY).
func (c *Conn) SetPassword(ctx context.Context, u db.User, password string) error {
	// TODO(builder)
	panic("not implemented")
}

// Grants implements db.Conn (SHOW GRANTS FOR).
func (c *Conn) Grants(ctx context.Context, u db.User) ([]string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Grant implements db.Conn. Privileges are checked against Capabilities.Privileges (never interpolated raw).
func (c *Conn) Grant(ctx context.Context, g db.GrantSpec) error {
	// TODO(builder)
	panic("not implemented")
}

// Revoke implements db.Conn.
func (c *Conn) Revoke(ctx context.Context, g db.GrantSpec) error {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Dump + import

// Dump implements db.Conn (mariadb-dump | mysqldump --single-transaction --routines --triggers).
func (c *Conn) Dump(ctx context.Context, database string, w io.Writer, sink progress.Sink) error {
	// TODO(builder): missing tool → apperr.Missing("mysqldump", hint).
	panic("not implemented")
}

// Import implements db.Conn (mariadb | mysql <db> < r).
func (c *Conn) Import(ctx context.Context, database string, r io.Reader, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

// quoteIdent backtick-quotes an identifier, doubling embedded backticks.
func quoteIdent(name string) string {
	// TODO(builder)
	panic("not implemented")
}

// quoteLiteral renders a value as an SQL literal for Statement.Preview only.
func quoteLiteral(v db.Value) string {
	// TODO(builder)
	panic("not implemented")
}

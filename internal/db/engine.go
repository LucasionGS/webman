// Package db is the engine-neutral database service: profiles, browsing,
// queries with history, row editing, admin, dump/import and template
// provisioning. Everything engine-specific (driver, SQL dialect, identifier
// quoting, row-edit SQL generation, dump tools) lives behind Engine/Conn in
// an engine subpackage (db/mysql) that registers itself in init(); app
// blank-imports each engine package.
//
// db imports config, system, progress and apperr. It must not import
// database/sql drivers; engine packages do.
package db

import (
	"context"
	"io"
	"sort"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/progress"
)

// Profile is a saved connection (stored in credentials.yaml).
type Profile = config.DBProfile

// DefaultEngine is used when Profile.Engine is "".
const DefaultEngine = "mariadb"

// Capabilities tells the service, CLI and TUI what an engine supports so
// they can hide commands, columns and actions that don't apply.
type Capabilities struct {
	Databases bool `json:"databases"` // create/drop databases
	Users     bool `json:"users"`     // list/create/drop users, set passwords
	Grants    bool `json:"grants"`    // grant/revoke privileges
	Dump      bool `json:"dump"`      // Dump
	Import    bool `json:"import"`    // Import
	RowEdit   bool `json:"row_edit"`  // PlanChange/Exec
	Sizes     bool `json:"sizes"`     // Database.SizeBytes / Table.SizeBytes are filled

	IdentQuote  string   `json:"ident_quote"` // identifier quote character, e.g. "`" or "\""
	Placeholder string   `json:"placeholder"` // "?" or "$1"
	Privileges  []string `json:"privileges"`  // grantable privilege names, e.g. ["ALL", "SELECT", ...]
	UserHosts   bool     `json:"user_hosts"`  // users are user@host pairs (MySQL) rather than plain names

	MaxDatabaseName int `json:"max_database_name"` // longest database name in characters; 0 = no limit
	MaxUserName     int `json:"max_user_name"`     // longest user name in characters; 0 = no limit
}

// EngineInfo describes a registered engine.
type EngineInfo struct {
	Name        string   `json:"name"`    // registry name, e.g. "mariadb"
	Aliases     []string `json:"aliases"` // other accepted Profile.Engine values, e.g. ["mysql"]
	Description string   `json:"description"`
	OptionKeys  []string `json:"option_keys"` // Profile.Options keys the engine understands
	DefaultPort int      `json:"default_port"`
}

// Engine is a database backend. It is stateless; Connect returns a Conn.
type Engine interface {
	Info() EngineInfo
	Capabilities() Capabilities
	// Connect opens and pings a connection for p (resolving PasswordCmd / ~/.my.cnf / socket auth).
	// Auth failures are apperr.BadArgs with a hint about the profile; an unreachable server is apperr.General.
	Connect(ctx context.Context, p Profile) (Conn, error)
}

// Conn is an open connection. Every method may return ErrUnsupported when the
// matching Capabilities flag is false. Identifiers passed in are raw names;
// the Conn quotes them. db "" means the profile's default database.
type Conn interface {
	Close() error
	// Server returns the server's product name and version.
	Server(ctx context.Context) (*ServerInfo, error)

	// Browse
	Databases(ctx context.Context) ([]Database, error)
	Tables(ctx context.Context, db string) ([]Table, error)
	Describe(ctx context.Context, db, table string) (*TableSchema, error)
	Rows(ctx context.Context, q RowsQuery) (*RowPage, error)

	// Query runs arbitrary SQL. Result sets are capped at maxRows (Truncated set).
	Query(ctx context.Context, db, sql string, maxRows int) (*QueryResult, error)

	// Row editing: PlanChange validates the key against the schema (refusing
	// tables without a primary/unique key with apperr.BadArgs) and returns the
	// engine's SQL for preview; Exec runs it in a transaction and rolls back if
	// more than one row would change.
	PlanChange(ctx context.Context, c RowChange) (*Statement, error)
	Exec(ctx context.Context, s *Statement) (*ExecResult, error)

	// Admin
	CreateDatabase(ctx context.Context, name string, opts DatabaseOptions) error
	DropDatabase(ctx context.Context, name string) error
	Users(ctx context.Context) ([]User, error)
	CreateUser(ctx context.Context, u User, password string) error
	DropUser(ctx context.Context, u User) error
	SetPassword(ctx context.Context, u User, password string) error
	Grants(ctx context.Context, u User) ([]string, error) // SHOW GRANTS lines
	Grant(ctx context.Context, g GrantSpec) error
	Revoke(ctx context.Context, g GrantSpec) error

	// Dump writes an SQL dump of db to w (engine dump tool, run as the current user). Import reads SQL from r into db.
	Dump(ctx context.Context, db string, w io.Writer, sink progress.Sink) error
	Import(ctx context.Context, db string, r io.Reader, opts ImportOptions, sink progress.Sink) error
}

// ErrUnsupported is returned by Conn methods an engine doesn't implement.
var ErrUnsupported = apperr.BadArg("This database engine does not support that operation.")

var (
	enginesMu sync.RWMutex
	engines   = map[string]Engine{} // by name and alias
)

// Register adds an engine under its name and aliases. Called from the engine package's init(). Panics on duplicates.
func Register(e Engine) {
	enginesMu.Lock()
	defer enginesMu.Unlock()
	info := e.Info()
	for _, n := range append([]string{info.Name}, info.Aliases...) {
		if _, dup := engines[n]; dup {
			panic("db: engine registered twice: " + n)
		}
		engines[n] = e
	}
}

// EngineFor returns the engine for a profile ("" = DefaultEngine). Unknown is apperr.BadArgs.
func EngineFor(p Profile) (Engine, error) {
	name := p.Engine
	if name == "" {
		name = DefaultEngine
	}
	enginesMu.RLock()
	e, ok := engines[name]
	enginesMu.RUnlock()
	if !ok {
		return nil, apperr.BadArg("Unknown database engine %q in profile %q.", name, p.Name).
			WithHint("Set `engine:` in credentials.yaml to one of the engines listed by `webman db profile list`.")
	}
	return e, nil
}

// Engines lists registered engines (each once), sorted by name.
func Engines() []EngineInfo {
	enginesMu.RLock()
	defer enginesMu.RUnlock()
	seen := map[string]bool{}
	var out []EngineInfo
	for _, e := range engines {
		info := e.Info()
		if !seen[info.Name] {
			seen[info.Name] = true
			out = append(out, info)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

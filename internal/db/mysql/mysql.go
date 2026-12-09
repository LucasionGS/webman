// Package mysql is the MariaDB/MySQL db.Engine over go-sql-driver/mysql. It
// registers as "mariadb" with the alias "mysql"; app blank-imports it.
//
// Profile.Options keys: tls ("true" | "skip-verify" | "false"), charset
// (default utf8mb4), timeout (Go duration, default 5s).
// Dump/import shell out to mariadb-dump|mysqldump and mariadb|mysql as the
// current user, passing the password via MYSQL_PWD (never on argv).
package mysql

import (
	"context"
	"database/sql"

	"github.com/LucasionGS/webman/internal/db"
	_ "github.com/go-sql-driver/mysql" // registers the "mysql" database/sql driver
)

// Name is the registry name.
const Name = "mariadb"

func init() {
	db.Register(Engine{})
}

// Engine is the MariaDB/MySQL engine.
type Engine struct{}

var _ db.Engine = Engine{}

// Info implements db.Engine.
func (Engine) Info() db.EngineInfo {
	return db.EngineInfo{
		Name:        Name,
		Aliases:     []string{"mysql"},
		Description: "MariaDB / MySQL",
		OptionKeys:  []string{"tls", "charset", "timeout"},
		DefaultPort: 3306,
	}
}

// Capabilities implements db.Engine.
func (Engine) Capabilities() db.Capabilities {
	return db.Capabilities{
		Databases:   true,
		Users:       true,
		Grants:      true,
		Dump:        true,
		Import:      true,
		RowEdit:     true,
		Sizes:       true,
		IdentQuote:  "`",
		Placeholder: "?",
		Privileges:  []string{"ALL", "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "INDEX", "REFERENCES", "CREATE VIEW", "SHOW VIEW", "TRIGGER", "EXECUTE", "LOCK TABLES", "CREATE TEMPORARY TABLES"},
		UserHosts:   true,
	}
}

// Connect implements db.Engine. Socket auth with an empty Socket probes
// /run/mysqld/mysqld.sock, /var/run/mysqld/mysqld.sock and /tmp/mysql.sock.
func (Engine) Connect(ctx context.Context, p db.Profile) (db.Conn, error) {
	// TODO(builder): DSN from profile (resolve PasswordCmd, ~/.my.cnf [client]), sql.Open + PingContext.
	panic("not implemented")
}

// Conn is an open MariaDB/MySQL connection.
type Conn struct {
	db      *sql.DB
	profile db.Profile
}

var _ db.Conn = (*Conn)(nil)

// Package mysql is the MariaDB/MySQL db.Engine over go-sql-driver/mysql. It
// registers as "mariadb" with the alias "mysql"; app blank-imports it.
//
// Profile.Options keys: tls ("true" | "skip-verify" | "preferred" | "false"),
// charset (default utf8mb4), timeout (Go duration, default 5s).
//
// Auth (Profile.Auth):
//   - socket: unix socket auth (the unix_socket / auth_socket plugin) as the
//     OS user running webman. The server checks the peer UID of the socket,
//     so logging in as root this way needs webman itself to run as root
//     (`sudo webman db ...`); there is no way to borrow root's identity from an
//     unprivileged process. Otherwise use a password profile or ~/.my.cnf.
//   - password: Profile.Password, or the output of Profile.PasswordCmd.
//   - mycnf: user, password, host, port and socket from the [client] group of
//     ~/.my.cnf (and [mysql]/[mariadb]/[client-mariadb]); profile fields win.
//
// Dump/import shell out to mariadb-dump|mysqldump and mariadb|mysql as the
// current user. Credentials go through an option file that the tool reads from
// an inherited pipe (--defaults-file=/dev/fd/3): never on argv, in the
// environment or on disk.
package mysql

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	osuser "os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/go-sql-driver/mysql"
)

// Name is the registry name.
const Name = "mariadb"

// socketPaths are probed in order when a socket profile has no Socket.
var socketPaths = []string{"/run/mysqld/mysqld.sock", "/var/run/mysqld/mysqld.sock", "/tmp/mysql.sock", "/var/lib/mysql/mysql.sock"}

func init() {
	db.Register(Engine{})
}

// Engine is the MariaDB/MySQL engine.
type Engine struct{}

var _ db.Engine = Engine{}
var _ db.SyntaxProvider = Engine{}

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
		Privileges:  privileges,
		UserHosts:   true,
		// MariaDB allows 64-character database names and 80-character user
		// names; MySQL allows 32, so provisioning stays within both.
		MaxDatabaseName: 64,
		MaxUserName:     32,
	}
}

// privileges are the grantable privileges, in Capabilities order.
var privileges = []string{"ALL", "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "INDEX", "REFERENCES", "CREATE VIEW", "SHOW VIEW", "TRIGGER", "EXECUTE", "LOCK TABLES", "CREATE TEMPORARY TABLES"}

// Syntax implements db.SyntaxProvider.
func (Engine) Syntax() db.Syntax {
	return db.Syntax{
		StringQuotes:       "'\"",
		IdentQuotes:        "`",
		HashComments:       true,
		BackslashEscapes:   true,
		ExecutableComments: true,
	}
}

// endpoint is a resolved connection target and login, shared by the driver and the client tools.
type endpoint struct {
	User     string
	Password string
	Net      string // "unix" | "tcp"
	Addr     string // socket path or host:port
	Database string
	TLS      string // "" | "true" | "skip-verify" | "preferred" | "false"
	Charset  string
	Timeout  time.Duration
}

// Connect implements db.Engine. Socket auth with an empty Socket probes
// /run/mysqld/mysqld.sock, /var/run/mysqld/mysqld.sock, /tmp/mysql.sock and /var/lib/mysql/mysql.sock.
func (Engine) Connect(ctx context.Context, p db.Profile) (db.Conn, error) {
	ep, err := resolve(ctx, p)
	if err != nil {
		return nil, err
	}
	cfg := mysql.NewConfig()
	cfg.User = ep.User
	cfg.Passwd = ep.Password
	cfg.Net = ep.Net
	cfg.Addr = ep.Addr
	cfg.DBName = ep.Database
	cfg.Timeout = ep.Timeout
	cfg.TLSConfig = ep.TLS
	cfg.ClientFoundRows = true // affected rows = matched rows, so a no-op row update still counts as found
	if err := cfg.Apply(mysql.Charset(ep.Charset, "")); err != nil {
		return nil, apperr.Wrap(apperr.BadArgs, err, "Invalid charset %q in profile %q.", ep.Charset, p.Name)
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, apperr.Wrap(apperr.BadArgs, err, "Invalid connection settings in profile %q.", p.Name)
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(4)
	pool.SetMaxIdleConns(2)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, connectError(err, p, ep)
	}
	c := &Conn{db: pool, profile: p, ep: ep}
	if err := c.loadSession(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	return c, nil
}

// resolve turns a profile into an endpoint (password command, ~/.my.cnf, socket probing, options).
func resolve(ctx context.Context, p db.Profile) (*endpoint, error) {
	ep := &endpoint{User: p.User, Database: p.Database, Charset: "utf8mb4", Timeout: 5 * time.Second}
	for k, v := range p.Options {
		switch k {
		case "tls":
			switch v {
			case "true", "skip-verify", "preferred", "false":
				ep.TLS = v
			default:
				return nil, apperr.BadArg("Invalid tls option %q in profile %q. Use true, skip-verify, preferred or false.", v, p.Name)
			}
		case "charset":
			if !isWord(v) {
				return nil, apperr.BadArg("Invalid charset option %q in profile %q.", v, p.Name)
			}
			ep.Charset = v
		case "timeout":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return nil, apperr.BadArg("Invalid timeout option %q in profile %q. Use a Go duration such as 5s.", v, p.Name)
			}
			ep.Timeout = d
		default:
			return nil, apperr.BadArg("Unknown option %q in profile %q.", k, p.Name).
				WithHint("The mariadb engine understands: tls, charset, timeout.")
		}
	}

	host, port, socket := p.Host, p.Port, p.Socket
	switch p.Auth {
	case config.DBAuthSocket, "":
		if ep.User == "" {
			u, err := osuser.Current()
			if err != nil {
				return nil, apperr.Wrap(apperr.General, err, "Failed to look up the current OS user for socket auth.")
			}
			ep.User = u.Username
		}
		path, err := findSocket(socket)
		if err != nil {
			return nil, err
		}
		ep.Net, ep.Addr = "unix", path
		return ep, nil
	case config.DBAuthPassword:
		ep.Password = p.Password
		if ep.Password == "" && p.PasswordCmd != "" {
			pw, err := runPasswordCmd(ctx, p)
			if err != nil {
				return nil, err
			}
			ep.Password = pw
		}
	case config.DBAuthMyCnf:
		cnf, path, err := readMyCnf()
		if err != nil {
			return nil, err
		}
		if ep.User == "" {
			ep.User = cnf["user"]
		}
		ep.Password = cnf["password"]
		if host == "" {
			host = cnf["host"]
		}
		if port == 0 && cnf["port"] != "" {
			if port, err = strconv.Atoi(cnf["port"]); err != nil {
				return nil, apperr.BadArg("Invalid port %q in %s.", cnf["port"], path)
			}
		}
		if socket == "" {
			socket = cnf["socket"]
		}
		if ep.User == "" {
			u, err := osuser.Current()
			if err != nil {
				return nil, apperr.Wrap(apperr.General, err, "Failed to look up the current OS user.")
			}
			ep.User = u.Username
		}
	default:
		return nil, apperr.BadArg("Unknown auth mode %q in profile %q. Use socket, password or mycnf.", p.Auth, p.Name)
	}

	if port == 0 {
		port = 3306
	}
	switch {
	case socket != "":
		ep.Net, ep.Addr = "unix", socket
	case host == "" || host == "localhost":
		// Like the mysql client, "localhost" means the local socket; fall back to TCP when there is none
		if path, err := findSocket(""); err == nil {
			ep.Net, ep.Addr = "unix", path
		} else {
			ep.Net, ep.Addr = "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		}
	default:
		ep.Net, ep.Addr = "tcp", net.JoinHostPort(host, strconv.Itoa(port))
	}
	return ep, nil
}

// findSocket returns path when set (it must exist), else the first socket in socketPaths that exists.
func findSocket(path string) (string, error) {
	if path != "" {
		if _, err := os.Stat(path); err != nil {
			return "", apperr.Wrap(apperr.General, err, "The database socket %s does not exist.", path).
				WithHint("Check that MariaDB/MySQL is running (`systemctl status mariadb`), or fix the profile's socket path.")
		}
		return path, nil
	}
	for _, p := range socketPaths {
		if fi, err := os.Stat(p); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return p, nil
		}
	}
	return "", apperr.Failed("No local MariaDB/MySQL socket was found (looked in %s).", strings.Join(socketPaths, ", ")).
		WithHint("Start the server (`sudo systemctl start mariadb`), or add a profile with --socket PATH or --host.")
}

// runPasswordCmd runs the profile's password command with sh and returns its first output line.
func runPasswordCmd(ctx context.Context, p db.Profile) (string, error) {
	res, err := system.Run(ctx, system.RunOptions{}, "sh", "-c", p.PasswordCmd)
	if err != nil {
		return "", apperr.Wrap(apperr.General, err, "Failed to run the password command of profile %q.", p.Name)
	}
	if !res.OK() {
		return "", apperr.BadArg("The password command of profile %q exited with code %d.", p.Name, res.ExitCode).
			WithDetail(strings.TrimSpace(res.Stderr)).
			WithHint("Fix it with `webman db profile add %s --auth password --password-cmd ...`.", p.Name)
	}
	pw, _, _ := strings.Cut(res.Stdout, "\n")
	pw = strings.TrimRight(pw, "\r")
	if pw == "" {
		return "", apperr.BadArg("The password command of profile %q printed nothing.", p.Name)
	}
	return pw, nil
}

// readMyCnf reads ~/.my.cnf and returns the keys of its client groups (later groups win).
func readMyCnf() (map[string]string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", apperr.Wrap(apperr.General, err, "Failed to find the home directory for ~/.my.cnf.")
	}
	path := filepath.Join(home, ".my.cnf")
	f, err := os.Open(path)
	if err != nil {
		return nil, path, apperr.Wrap(apperr.BadArgs, err, "Failed to read %s.", path).
			WithHint("Create it with a [client] group (user=, password=, socket= or host=), or use another auth mode.")
	}
	defer f.Close()
	return parseMyCnf(bufio.NewScanner(f)), path, nil
}

// parseMyCnf parses option-file lines, keeping [client], [mysql], [mariadb] and
// [client-mariadb] keys. Like the client library, it cuts # comments outside
// quotes, strips one pair of enclosing quotes and decodes \\, \n, \t, \r, \b and \s.
//
// Example:
// [client]
// user = app
// password = "s3cret # not a comment"
func parseMyCnf(sc *bufio.Scanner) map[string]string {
	out := map[string]string{}
	inClient := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' || line[0] == '!' {
			continue
		}
		if line[0] == '[' {
			group := strings.ToLower(strings.Trim(line, "[] "))
			inClient = group == "client" || group == "mysql" || group == "mariadb" || group == "client-mariadb"
			continue
		}
		if !inClient {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "_", "-")
		out[key] = optionFileValue(value)
	}
	return out
}

// optionFileValue decodes one option-file value.
func optionFileValue(v string) string {
	var quote byte
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote == 0 && c == '#':
			v = v[:i]
		}
	}
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	}
	if !strings.Contains(v, `\`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] != '\\' || i+1 == len(v) {
			b.WriteByte(v[i])
			continue
		}
		i++
		switch v[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'b':
			b.WriteByte('\b')
		case 's':
			b.WriteByte(' ')
		case '\\':
			b.WriteByte('\\')
		default: // unknown escapes are kept as written
			b.WriteByte('\\')
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

// connectError maps a failed ping to an apperr with a hint for the profile.
func connectError(err error, p db.Profile, ep *endpoint) error {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		switch me.Number {
		case 1045, 1698: // access denied
			e := apperr.Wrap(apperr.BadArgs, err, "Access denied for user %q (profile %q).", ep.User, p.Name)
			switch p.Auth {
			case config.DBAuthSocket, "":
				return e.WithHint("Socket auth logs in as the OS user %q. Create a matching account (`CREATE USER '%s'@'localhost' IDENTIFIED VIA unix_socket`), run webman as a user that has one (root needs `sudo webman ...`), or add a password profile with `webman db profile add NAME --auth password --user USER`.", ep.User, ep.User)
			case config.DBAuthMyCnf:
				return e.WithHint("Check the user and password in ~/.my.cnf.")
			}
			return e.WithHint("Check the user and password of the profile, then save it again with `webman db profile add %s ...`.", p.Name)
		case 1044, 1049: // no access to / unknown default database
			return apperr.Wrap(apperr.BadArgs, err, "Can't use the default database %q of profile %q: %s", ep.Database, p.Name, me.Message)
		}
		return apperr.Wrap(apperr.General, err, "The database server refused the connection: %s", me.Message)
	}
	where := ep.Addr
	return apperr.Wrap(apperr.General, err, "Could not connect to the database server at %s (profile %q).", where, p.Name).
		WithHint("Check that MariaDB/MySQL is running (`systemctl status mariadb`) and that the profile's host, port or socket is right.")
}

// isWord reports whether s is a non-empty run of letters, digits and underscores (charset and collation names).
func isWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

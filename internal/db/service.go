package db

import (
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/progress"
)

// ImplicitProfileName is the profile used when no profile is saved: the local
// server over its unix socket, logging in as the current OS user.
const ImplicitProfileName = "local"

// DefaultMaxRows caps Query result sets when maxRows is 0.
const DefaultMaxRows = 1000

// defaultPageSize is used when neither RowsQuery.Limit nor config.DB.PageSize is set.
const defaultPageSize = 50

var profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Service is the database API used by cli, tui, api and app workflows. Every
// method that touches a server takes a profile name ("" = config.DB.DefaultProfile,
// else the first profile). Connections are opened lazily and cached per profile.
// Methods check the engine's Capabilities first and return ErrUnsupported.
type Service struct {
	cfg       *config.Config
	creds     *config.Credentials
	paths     config.Paths
	saveCreds func() error // persists creds after profile changes

	mu    sync.Mutex
	conns map[string]Conn
}

// NewService creates the DB service. saveCreds is called after profile changes.
func NewService(cfg *config.Config, creds *config.Credentials, paths config.Paths, saveCreds func() error) *Service {
	return &Service{cfg: cfg, creds: creds, paths: paths, saveCreds: saveCreds, conns: map[string]Conn{}}
}

// Close closes all cached connections.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for name, c := range s.conns {
		errs = append(errs, c.Close())
		delete(s.conns, name)
	}
	return errors.Join(errs...)
}

// dropConn closes and forgets the cached connection of a profile.
func (s *Service) dropConn(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.conns[name]; ok {
		_ = c.Close()
		delete(s.conns, name)
	}
}

// unsupported is the error for an action the profile's engine can't do.
func unsupported(p *Profile, action string) error {
	engine := p.Engine
	if engine == "" {
		engine = DefaultEngine
	}
	return apperr.BadArg("The %s engine (profile %q) does not support %s.", engine, p.Name, action)
}

//#region Profiles

// ProfileInfo is a profile plus its engine for listings (secrets omitted by Profile's json tags).
type ProfileInfo struct {
	Profile
	Default      bool         `json:"default"`
	Implicit     bool         `json:"implicit,omitempty"` // not saved: the built-in local socket profile used while no profile exists
	Capabilities Capabilities `json:"capabilities"`
}

// implicitProfile is used while credentials.yaml has no profiles.
func implicitProfile() Profile {
	return Profile{Name: ImplicitProfileName, Engine: DefaultEngine, Auth: config.DBAuthSocket}
}

// Profiles lists saved profiles. Without any, it lists the implicit local socket profile.
func (s *Service) Profiles() []ProfileInfo {
	def, _ := s.Profile("")
	var out []ProfileInfo
	list := s.creds.DBProfiles
	implicit := len(list) == 0
	if implicit {
		list = []Profile{implicitProfile()}
	}
	for _, p := range list {
		info := ProfileInfo{Profile: p, Implicit: implicit, Default: def != nil && def.Name == p.Name}
		if e, err := EngineFor(p); err == nil {
			info.Capabilities = e.Capabilities()
		}
		out = append(out, info)
	}
	return out
}

// Profile returns a profile by name ("" = default). Unknown is apperr.BadArgs with a hint to `webman db profile add`.
// The result is a copy.
func (s *Service) Profile(name string) (*Profile, error) {
	if name == "" {
		name = s.cfg.DB.DefaultProfile
	}
	if name == "" {
		if len(s.creds.DBProfiles) > 0 {
			p := s.creds.DBProfiles[0]
			return &p, nil
		}
		p := implicitProfile()
		return &p, nil
	}
	if p := s.creds.Profile(name); p != nil {
		cp := *p
		return &cp, nil
	}
	if name == ImplicitProfileName && len(s.creds.DBProfiles) == 0 {
		p := implicitProfile()
		return &p, nil
	}
	if name == s.cfg.DB.DefaultProfile {
		return nil, apperr.BadArg("The default database profile %q does not exist.", name).
			WithHint("Add it with `webman db profile add %s`, or change `db.default_profile` with `webman config set`.", name)
	}
	return nil, apperr.BadArg("Unknown database profile %q.", name).
		WithHint("List profiles with `webman db profile list`, or add one with `webman db profile add %s`.", name)
}

// AddProfile validates (name format, known engine), optionally tests the connection, and saves.
// An existing name is replaced.
func (s *Service) AddProfile(ctx context.Context, p Profile, test bool) error {
	if !profileName.MatchString(p.Name) {
		return apperr.BadArg("Invalid profile name %q. It must match the regex: ^[a-z0-9][a-z0-9-]*$", p.Name).WithUsage()
	}
	if p.Auth == "" {
		p.Auth = config.DBAuthSocket
	}
	e, err := EngineFor(p)
	if err != nil {
		return err
	}
	switch p.Auth {
	case config.DBAuthSocket, config.DBAuthMyCnf:
		if p.Password != "" || p.PasswordCmd != "" {
			return apperr.BadArg("Profiles with %s auth don't use a password.", p.Auth).
				WithHint("Use `--auth password` to log in with a password.")
		}
	case config.DBAuthPassword:
		if p.Password == "" && p.PasswordCmd == "" {
			return apperr.BadArg("A password profile needs a password or a password command.").
				WithHint("Pass --password-stdin, --password-cmd, or run in a terminal to be prompted.")
		}
		if p.User == "" {
			return apperr.BadArg("A password profile needs a user.").WithHint("Pass it with --user.")
		}
	default:
		return apperr.BadArg("Unknown auth mode %q. Use socket, password or mycnf.", p.Auth).WithUsage()
	}
	keys := e.Info().OptionKeys
	for k := range p.Options {
		if !slices.Contains(keys, k) {
			return apperr.BadArg("Unknown option %q for the %s engine.", k, e.Info().Name).
				WithHint("Known options: %s.", strings.Join(keys, ", "))
		}
	}
	if test {
		c, err := e.Connect(ctx, p)
		if err != nil {
			return err
		}
		_ = c.Close()
	}
	replaced := false
	for i := range s.creds.DBProfiles {
		if s.creds.DBProfiles[i].Name == p.Name {
			s.creds.DBProfiles[i] = p
			replaced = true
		}
	}
	if !replaced {
		s.creds.DBProfiles = append(s.creds.DBProfiles, p)
	}
	s.dropConn(p.Name)
	return s.saveCreds()
}

// RemoveProfile deletes a saved profile.
func (s *Service) RemoveProfile(name string) error {
	i := slices.IndexFunc(s.creds.DBProfiles, func(p Profile) bool { return p.Name == name })
	if i < 0 {
		return apperr.BadArg("Unknown database profile %q.", name).WithHint("List profiles with `webman db profile list`.")
	}
	s.creds.DBProfiles = slices.Delete(s.creds.DBProfiles, i, i+1)
	s.dropConn(name)
	return s.saveCreds()
}

// Capabilities returns the engine capabilities for a profile.
func (s *Service) Capabilities(profile string) (Capabilities, error) {
	p, err := s.Profile(profile)
	if err != nil {
		return Capabilities{}, err
	}
	e, err := EngineFor(*p)
	if err != nil {
		return Capabilities{}, err
	}
	return e.Capabilities(), nil
}

// Conn returns the cached connection for a profile, connecting on first use.
func (s *Service) Conn(ctx context.Context, profile string) (Conn, error) {
	c, _, err := s.conn(ctx, profile, "", nil)
	return c, err
}

// conn resolves the profile, checks the capability need (when set) and returns the cached connection.
func (s *Service) conn(ctx context.Context, profile, action string, need func(Capabilities) bool) (Conn, *Profile, error) {
	p, err := s.Profile(profile)
	if err != nil {
		return nil, nil, err
	}
	e, err := EngineFor(*p)
	if err != nil {
		return nil, nil, err
	}
	if need != nil && !need(e.Capabilities()) {
		return nil, nil, unsupported(p, action)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.conns[p.Name]; ok {
		return c, p, nil
	}
	c, err := e.Connect(ctx, *p)
	if err != nil {
		return nil, nil, err
	}
	s.conns[p.Name] = c
	return c, p, nil
}

// Test connects and returns server info.
func (s *Service) Test(ctx context.Context, profile string) (*ServerInfo, error) {
	c, err := s.Conn(ctx, profile)
	if err != nil {
		return nil, err
	}
	return c.Server(ctx)
}

//#endregion

//#region Browse + query

// Databases lists databases.
func (s *Service) Databases(ctx context.Context, profile string) ([]Database, error) {
	c, err := s.Conn(ctx, profile)
	if err != nil {
		return nil, err
	}
	return c.Databases(ctx)
}

// Tables lists tables in db.
func (s *Service) Tables(ctx context.Context, profile, db string) ([]Table, error) {
	c, err := s.Conn(ctx, profile)
	if err != nil {
		return nil, err
	}
	return c.Tables(ctx, db)
}

// Describe returns a table's schema.
func (s *Service) Describe(ctx context.Context, profile, db, table string) (*TableSchema, error) {
	if table == "" {
		return nil, apperr.BadArg("No table given.").WithUsage()
	}
	c, err := s.Conn(ctx, profile)
	if err != nil {
		return nil, err
	}
	return c.Describe(ctx, db, table)
}

// Rows returns a page of rows (Limit 0 = config.DB.PageSize).
func (s *Service) Rows(ctx context.Context, profile string, q RowsQuery) (*RowPage, error) {
	if q.Table == "" {
		return nil, apperr.BadArg("No table given.").WithUsage()
	}
	if q.Limit < 0 || q.Offset < 0 {
		return nil, apperr.BadArg("Limit and offset can't be negative.").WithUsage()
	}
	if q.Limit == 0 {
		q.Limit = s.cfg.DB.PageSize
	}
	if q.Limit <= 0 {
		q.Limit = defaultPageSize
	}
	c, err := s.Conn(ctx, profile)
	if err != nil {
		return nil, err
	}
	return c.Rows(ctx, q)
}

// Statements splits sql into statements with the profile engine's syntax, without connecting.
func (s *Service) Statements(profile, sql string) ([]string, error) {
	syn, err := s.syntax(profile)
	if err != nil {
		return nil, err
	}
	return SplitStatements(sql, syn), nil
}

// Destructive returns, for each statement of sql, why it needs confirmation ("" = it doesn't). See Destructive.
func (s *Service) Destructive(profile, sql string) ([]string, error) {
	syn, err := s.syntax(profile)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, st := range SplitStatements(sql, syn) {
		out = append(out, Destructive(st, syn))
	}
	return out, nil
}

func (s *Service) syntax(profile string) (Syntax, error) {
	p, err := s.Profile(profile)
	if err != nil {
		return Syntax{}, err
	}
	e, err := EngineFor(*p)
	if err != nil {
		return Syntax{}, err
	}
	return SyntaxOf(e), nil
}

// Query runs SQL and appends it to the SQL history (maxRows 0 = 1000).
// sql must be one statement; split scripts with Statements and run them one by one.
func (s *Service) Query(ctx context.Context, profile, db, sql string, maxRows int) (*QueryResult, error) {
	stmts, err := s.Statements(profile, sql)
	if err != nil {
		return nil, err
	}
	switch {
	case len(stmts) == 0:
		return nil, apperr.BadArg("No SQL statement given.").WithUsage()
	case len(stmts) > 1:
		return nil, apperr.BadArg("The SQL has %d statements, but only one is run at a time.", len(stmts)).
			WithHint("Pass --multi to `webman db query` to run them one after another.")
	}
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}
	c, p, err := s.conn(ctx, profile, "", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.Query(ctx, db, stmts[0], maxRows)
	if herr := s.appendHistory(HistoryItem{Time: time.Now(), Profile: p.Name, DB: db, SQL: stmts[0], OK: err == nil}); herr != nil && err == nil {
		return res, herr
	}
	return res, err
}

// History returns the newest SQL history items (limit 0 = all), newest first.
func (s *Service) History(limit int) ([]HistoryItem, error) {
	items, err := readHistory(s.paths.SQLHistoryFile)
	if err != nil {
		return nil, err
	}
	slices.Reverse(items)
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

//#endregion

//#region Row editing

// PlanChange returns the engine's statement for a row change, for preview.
func (s *Service) PlanChange(ctx context.Context, profile string, c RowChange) (*Statement, error) {
	switch c.Kind {
	case ChangeUpdate, ChangeInsert, ChangeDelete:
	default:
		return nil, apperr.BadArg("Unknown row change kind %q. Use update, insert or delete.", c.Kind)
	}
	if c.Table == "" {
		return nil, apperr.BadArg("No table given.").WithUsage()
	}
	conn, _, err := s.conn(ctx, profile, "row editing", func(cp Capabilities) bool { return cp.RowEdit })
	if err != nil {
		return nil, err
	}
	return conn.PlanChange(ctx, c)
}

// ApplyChange executes a planned statement (callers confirm the Preview first).
// The statement is planned again from st.Change, so SQL from an untrusted
// caller never runs; if the new plan differs from st.SQL the table changed
// since the preview and nothing is executed.
func (s *Service) ApplyChange(ctx context.Context, profile string, st *Statement) (*ExecResult, error) {
	if st == nil {
		return nil, apperr.BadArg("No statement given.")
	}
	planned, err := s.PlanChange(ctx, profile, st.Change)
	if err != nil {
		return nil, err
	}
	if st.SQL != "" && st.SQL != planned.SQL {
		return nil, apperr.BadArg("The table changed since the statement was previewed, so nothing was written.").
			WithHint("Preview the change again.")
	}
	conn, err := s.Conn(ctx, profile)
	if err != nil {
		return nil, err
	}
	res, err := conn.Exec(ctx, planned)
	if err != nil {
		return nil, err
	}
	res.SQL = planned.SQL
	res.Preview = planned.Preview
	return res, nil
}

//#endregion

//#region Admin

func needDatabases(c Capabilities) bool { return c.Databases }
func needUsers(c Capabilities) bool     { return c.Users }
func needGrants(c Capabilities) bool    { return c.Grants }

// CreateDatabase creates a database.
func (s *Service) CreateDatabase(ctx context.Context, profile, name string, opts DatabaseOptions) error {
	if name == "" {
		return apperr.BadArg("No database name given.").WithUsage()
	}
	c, _, err := s.conn(ctx, profile, "creating databases", needDatabases)
	if err != nil {
		return err
	}
	return c.CreateDatabase(ctx, name, opts)
}

// DropDatabase drops a database. Refuses system databases with apperr.BadArgs.
func (s *Service) DropDatabase(ctx context.Context, profile, name string) error {
	if name == "" {
		return apperr.BadArg("No database name given.").WithUsage()
	}
	c, _, err := s.conn(ctx, profile, "dropping databases", needDatabases)
	if err != nil {
		return err
	}
	dbs, err := c.Databases(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(dbs, func(d Database) bool { return d.Name == name })
	if i < 0 {
		return apperr.BadArg("Database %q does not exist.", name).WithHint("List databases with `webman db list`.")
	}
	if dbs[i].System {
		return apperr.BadArg("Refusing to drop the system database %q.", name)
	}
	return c.DropDatabase(ctx, name)
}

// account fills the default host for engines with user@host accounts.
func account(caps Capabilities, u User) (User, error) {
	if u.Name == "" {
		return u, apperr.BadArg("No user name given.").WithUsage()
	}
	if caps.UserHosts && u.Host == "" {
		u.Host = "localhost"
	}
	if !caps.UserHosts {
		u.Host = ""
	}
	return u, nil
}

// userConn returns the connection and the normalised account for a user action.
func (s *Service) userConn(ctx context.Context, profile string, u User, action string, need func(Capabilities) bool) (Conn, User, error) {
	c, p, err := s.conn(ctx, profile, action, need)
	if err != nil {
		return nil, u, err
	}
	e, err := EngineFor(*p)
	if err != nil {
		return nil, u, err
	}
	u, err = account(e.Capabilities(), u)
	return c, u, err
}

// Users lists accounts.
func (s *Service) Users(ctx context.Context, profile string) ([]User, error) {
	c, _, err := s.conn(ctx, profile, "listing users", needUsers)
	if err != nil {
		return nil, err
	}
	return c.Users(ctx)
}

// CreateUser creates an account.
func (s *Service) CreateUser(ctx context.Context, profile string, u User, password string) error {
	c, u, err := s.userConn(ctx, profile, u, "creating users", needUsers)
	if err != nil {
		return err
	}
	if password == "" {
		return apperr.BadArg("No password given for the new user.")
	}
	return c.CreateUser(ctx, u, password)
}

// DropUser drops an account.
func (s *Service) DropUser(ctx context.Context, profile string, u User) error {
	c, u, err := s.userConn(ctx, profile, u, "dropping users", needUsers)
	if err != nil {
		return err
	}
	return c.DropUser(ctx, u)
}

// SetPassword changes an account's password.
func (s *Service) SetPassword(ctx context.Context, profile string, u User, password string) error {
	c, u, err := s.userConn(ctx, profile, u, "setting passwords", needUsers)
	if err != nil {
		return err
	}
	if password == "" {
		return apperr.BadArg("No password given.")
	}
	return c.SetPassword(ctx, u, password)
}

// Grants lists an account's grants.
func (s *Service) Grants(ctx context.Context, profile string, u User) ([]string, error) {
	c, u, err := s.userConn(ctx, profile, u, "listing grants", needGrants)
	if err != nil {
		return nil, err
	}
	return c.Grants(ctx, u)
}

// Grant grants privileges.
func (s *Service) Grant(ctx context.Context, profile string, g GrantSpec) error {
	c, u, err := s.userConn(ctx, profile, g.User, "grants", needGrants)
	if err != nil {
		return err
	}
	g.User = u
	if g.Database == "" {
		return apperr.BadArg("No database given for the grant.").WithUsage()
	}
	if len(g.Privileges) == 0 {
		g.Privileges = []string{"ALL"}
	}
	return c.Grant(ctx, g)
}

// Revoke revokes privileges.
func (s *Service) Revoke(ctx context.Context, profile string, g GrantSpec) error {
	c, u, err := s.userConn(ctx, profile, g.User, "grants", needGrants)
	if err != nil {
		return err
	}
	g.User = u
	if g.Database == "" {
		return apperr.BadArg("No database given for the revoke.").WithUsage()
	}
	if len(g.Privileges) == 0 {
		g.Privileges = []string{"ALL"}
	}
	return c.Revoke(ctx, g)
}

//#endregion

//#region Dump + import

// Dump writes an SQL dump of db to w.
func (s *Service) Dump(ctx context.Context, profile, db string, w io.Writer, sink progress.Sink) error {
	if db == "" {
		return apperr.BadArg("No database given.").WithUsage()
	}
	c, _, err := s.conn(ctx, profile, "dumps", func(c Capabilities) bool { return c.Dump })
	if err != nil {
		return err
	}
	return c.Dump(ctx, db, w, progress.Or(sink))
}

// Import loads SQL from r into db. See ImportOptions for client commands in the input.
func (s *Service) Import(ctx context.Context, profile, db string, r io.Reader, opts ImportOptions, sink progress.Sink) error {
	if db == "" {
		return apperr.BadArg("No database given.").WithUsage()
	}
	c, _, err := s.conn(ctx, profile, "imports", func(c Capabilities) bool { return c.Import })
	if err != nil {
		return err
	}
	return c.Import(ctx, db, r, opts, progress.Or(sink))
}

//#endregion

//#region Provisioning

// ProvisionRequest creates a project database with its own user (template `database:` block).
type ProvisionRequest struct {
	Profile  string `json:"profile"`            // "" = config.DB.ProvisionProfile, then default
	Name     string `json:"name"`               // database name, e.g. "example_com" (derived from the domain by the caller)
	User     string `json:"user,omitempty"`     // "" = Name (truncated to the engine's user name limit)
	Host     string `json:"host,omitempty"`     // "" = "localhost" when the engine has UserHosts
	Password string `json:"password,omitempty"` // "" = random 24 chars
}

// Provisioned is the result of Provision, used to render template env files.
type Provisioned struct {
	Profile  string `json:"profile"`
	Engine   string `json:"engine"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Host     string `json:"host"`     // account host
	Password string `json:"password"` // shown once; not stored by webman
	Server   string `json:"server"`   // host apps connect to (profile Host, or "localhost")
	Port     int    `json:"port"`
	Socket   string `json:"socket,omitempty"`
}

// truncateName cuts a name to max characters (0 = no limit) and trims trailing underscores.
func truncateName(name string, max int) string {
	if max > 0 && len([]rune(name)) > max {
		name = string([]rune(name)[:max])
	}
	if t := strings.TrimRight(name, "_"); t != "" {
		return t
	}
	return name
}

// Provision creates the database, the user and an ALL grant on it through
// the Conn interface (no raw SQL), undoing what it created on failure. An
// existing database or user is an error: Provision never reuses one.
func (s *Service) Provision(ctx context.Context, req ProvisionRequest) (*Provisioned, error) {
	profile := req.Profile
	if profile == "" {
		profile = s.cfg.DB.ProvisionProfile
	}
	c, p, err := s.conn(ctx, profile, "provisioning databases", func(c Capabilities) bool { return c.Databases && c.Users && c.Grants })
	if err != nil {
		return nil, err
	}
	e, err := EngineFor(*p)
	if err != nil {
		return nil, err
	}
	caps := e.Capabilities()
	info := e.Info()

	name := truncateName(req.Name, caps.MaxDatabaseName)
	if name == "" {
		return nil, apperr.BadArg("No database name given for provisioning.")
	}
	u := User{Name: req.User}
	if u.Name == "" {
		u.Name = name
	}
	u.Name = truncateName(u.Name, caps.MaxUserName)
	u.Host = req.Host
	if u, err = account(caps, u); err != nil {
		return nil, err
	}
	password := req.Password
	if password == "" {
		if password, err = GeneratePassword(PasswordLength); err != nil {
			return nil, err
		}
	}

	// Refuse to reuse anything that already exists
	dbs, err := c.Databases(ctx)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(dbs, func(d Database) bool { return d.Name == name }) {
		return nil, apperr.BadArg("Database %q already exists, so it was not reused.", name).
			WithHint("Drop it with `webman db drop %s` if it is left over, or set up the database by hand.", name)
	}
	users, err := c.Users(ctx)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(users, func(x User) bool { return x.Name == u.Name && x.Host == u.Host }) {
		return nil, apperr.BadArg("Database user %s already exists, so it was not reused.", accountLabel(u)).
			WithHint("Drop it with `webman db user drop %s` if it is left over, or set up the database by hand.", u.Name)
	}

	// Create, undoing on failure (even when ctx was cancelled)
	undo := context.WithoutCancel(ctx)
	if err := c.CreateDatabase(ctx, name, DatabaseOptions{}); err != nil {
		return nil, err
	}
	if err := c.CreateUser(ctx, u, password); err != nil {
		_ = c.DropDatabase(undo, name)
		return nil, err
	}
	if err := c.Grant(ctx, GrantSpec{User: u, Database: name, Privileges: []string{"ALL"}}); err != nil {
		_ = c.DropUser(undo, u)
		_ = c.DropDatabase(undo, name)
		return nil, err
	}

	out := &Provisioned{
		Profile:  p.Name,
		Engine:   info.Name,
		Name:     name,
		User:     u.Name,
		Host:     u.Host,
		Password: password,
		Server:   p.Host,
		Port:     p.Port,
		Socket:   p.Socket,
	}
	if out.Server == "" {
		out.Server = "localhost"
	}
	if out.Port == 0 {
		out.Port = info.DefaultPort
	}
	return out, nil
}

// accountLabel renders a user as 'name'@'host' (or just the name without a host) for messages.
func accountLabel(u User) string {
	if u.Host == "" {
		return "'" + u.Name + "'"
	}
	return "'" + u.Name + "'@'" + u.Host + "'"
}

//#endregion

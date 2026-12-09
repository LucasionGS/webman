package db

import (
	"context"
	"io"
	"sync"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/progress"
)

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
	// TODO(builder)
	panic("not implemented")
}

//#region Profiles

// ProfileInfo is a profile plus its engine for listings (secrets omitted by Profile's json tags).
type ProfileInfo struct {
	Profile
	Default      bool         `json:"default"`
	Capabilities Capabilities `json:"capabilities"`
}

// Profiles lists saved profiles.
func (s *Service) Profiles() []ProfileInfo {
	// TODO(builder)
	panic("not implemented")
}

// Profile returns a profile by name ("" = default). Unknown is apperr.BadArgs with a hint to `webman db profile add`.
func (s *Service) Profile(name string) (*Profile, error) {
	// TODO(builder)
	panic("not implemented")
}

// AddProfile validates (name format, known engine), optionally tests the connection, and saves.
// An existing name is replaced.
func (s *Service) AddProfile(ctx context.Context, p Profile, test bool) error {
	// TODO(builder)
	panic("not implemented")
}

// RemoveProfile deletes a saved profile.
func (s *Service) RemoveProfile(name string) error {
	// TODO(builder)
	panic("not implemented")
}

// Capabilities returns the engine capabilities for a profile.
func (s *Service) Capabilities(profile string) (Capabilities, error) {
	// TODO(builder)
	panic("not implemented")
}

// Conn returns the cached connection for a profile, connecting on first use.
func (s *Service) Conn(ctx context.Context, profile string) (Conn, error) {
	// TODO(builder)
	panic("not implemented")
}

// Test connects and returns server info.
func (s *Service) Test(ctx context.Context, profile string) (*ServerInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Browse + query

// Databases lists databases.
func (s *Service) Databases(ctx context.Context, profile string) ([]Database, error) {
	// TODO(builder)
	panic("not implemented")
}

// Tables lists tables in db.
func (s *Service) Tables(ctx context.Context, profile, db string) ([]Table, error) {
	// TODO(builder)
	panic("not implemented")
}

// Describe returns a table's schema.
func (s *Service) Describe(ctx context.Context, profile, db, table string) (*TableSchema, error) {
	// TODO(builder)
	panic("not implemented")
}

// Rows returns a page of rows (Limit 0 = config.DB.PageSize).
func (s *Service) Rows(ctx context.Context, profile string, q RowsQuery) (*RowPage, error) {
	// TODO(builder)
	panic("not implemented")
}

// Query runs SQL and appends it to the SQL history (maxRows 0 = 1000).
func (s *Service) Query(ctx context.Context, profile, db, sql string, maxRows int) (*QueryResult, error) {
	// TODO(builder)
	panic("not implemented")
}

// History returns the newest SQL history items (limit 0 = all), newest first.
func (s *Service) History(limit int) ([]HistoryItem, error) {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Row editing

// PlanChange returns the engine's statement for a row change, for preview.
func (s *Service) PlanChange(ctx context.Context, profile string, c RowChange) (*Statement, error) {
	// TODO(builder)
	panic("not implemented")
}

// ApplyChange executes a planned statement (callers confirm the Preview first).
func (s *Service) ApplyChange(ctx context.Context, profile string, st *Statement) (*ExecResult, error) {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Admin

// CreateDatabase creates a database.
func (s *Service) CreateDatabase(ctx context.Context, profile, name string, opts DatabaseOptions) error {
	// TODO(builder)
	panic("not implemented")
}

// DropDatabase drops a database. Refuses system databases with apperr.BadArgs.
func (s *Service) DropDatabase(ctx context.Context, profile, name string) error {
	// TODO(builder)
	panic("not implemented")
}

// Users lists accounts.
func (s *Service) Users(ctx context.Context, profile string) ([]User, error) {
	// TODO(builder)
	panic("not implemented")
}

// CreateUser creates an account.
func (s *Service) CreateUser(ctx context.Context, profile string, u User, password string) error {
	// TODO(builder)
	panic("not implemented")
}

// DropUser drops an account.
func (s *Service) DropUser(ctx context.Context, profile string, u User) error {
	// TODO(builder)
	panic("not implemented")
}

// SetPassword changes an account's password.
func (s *Service) SetPassword(ctx context.Context, profile string, u User, password string) error {
	// TODO(builder)
	panic("not implemented")
}

// Grants lists an account's grants.
func (s *Service) Grants(ctx context.Context, profile string, u User) ([]string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Grant grants privileges.
func (s *Service) Grant(ctx context.Context, profile string, g GrantSpec) error {
	// TODO(builder)
	panic("not implemented")
}

// Revoke revokes privileges.
func (s *Service) Revoke(ctx context.Context, profile string, g GrantSpec) error {
	// TODO(builder)
	panic("not implemented")
}

//#endregion

//#region Dump + import

// Dump writes an SQL dump of db to w.
func (s *Service) Dump(ctx context.Context, profile, db string, w io.Writer, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

// Import loads SQL from r into db.
func (s *Service) Import(ctx context.Context, profile, db string, r io.Reader, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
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

// Provision creates the database, the user and an ALL grant on it through
// the Conn interface (no raw SQL), undoing what it created on failure.
func (s *Service) Provision(ctx context.Context, req ProvisionRequest) (*Provisioned, error) {
	// TODO(builder): CreateDatabase → CreateUser → Grant; on error DropUser/DropDatabase.
	panic("not implemented")
}

//#endregion

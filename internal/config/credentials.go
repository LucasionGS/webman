package config

import (
	"errors"
	"io/fs"
	"os"

	"github.com/LucasionGS/webman/internal/apperr"
	"go.yaml.in/yaml/v3"
)

// Credentials is the content of credentials.yaml (mode 0600). It is never
// printed by `config get` or `--json` output; secret fields are tagged `json:"-"`.
type Credentials struct {
	// DNS holds secret options per DNS provider name, e.g. `dns: { cloudflare: { api_token: "..." } }`.
	DNS map[string]ProviderOptions `yaml:"dns,omitempty" json:"-"`

	// DBProfiles are the saved database connections.
	DBProfiles []DBProfile `yaml:"db_profiles,omitempty" json:"db_profiles,omitempty"`
}

// DB auth modes for DBProfile.Auth.
const (
	DBAuthSocket   = "socket"   // unix socket auth as the current OS user (or User)
	DBAuthPassword = "password" // Password or PasswordCmd
	DBAuthMyCnf    = "mycnf"    // read user/password/host/socket from ~/.my.cnf [client]
)

// DBProfile is a saved database connection. db.Profile is an alias of this type.
type DBProfile struct {
	Name   string `yaml:"name" json:"name"`     // unique, [a-z0-9-]+
	Engine string `yaml:"engine" json:"engine"` // registered db engine name, e.g. "mariadb" (also used for MySQL); "" = "mariadb"
	Auth   string `yaml:"auth" json:"auth"`     // DBAuthSocket | DBAuthPassword | DBAuthMyCnf

	// Connection
	Host   string `yaml:"host,omitempty" json:"host,omitempty"`     // "" = engine default (localhost)
	Port   int    `yaml:"port,omitempty" json:"port,omitempty"`     // 0 = engine default
	Socket string `yaml:"socket,omitempty" json:"socket,omitempty"` // unix socket path; "" = TCP, or the engine's detected socket for DBAuthSocket
	User   string `yaml:"user,omitempty" json:"user,omitempty"`     // "" = current OS user (socket) / from ~/.my.cnf

	// Secrets
	Password    string `yaml:"password,omitempty" json:"-"`     // plain password (DBAuthPassword)
	PasswordCmd string `yaml:"password_cmd,omitempty" json:"-"` // shell command printing the password, used when Password is ""

	Database string `yaml:"database,omitempty" json:"database,omitempty"` // default database; "" = none

	// Options holds engine-specific settings, e.g. `{ tls: "skip-verify", charset: "utf8mb4" }`. Each engine documents its keys.
	Options map[string]string `yaml:"options,omitempty" json:"options,omitempty"`
}

// LoadCredentials reads credentials.yaml. A missing file returns empty credentials.
func LoadCredentials(p Paths) (*Credentials, error) {
	creds := &Credentials{}
	data, err := os.ReadFile(p.CredentialsFile)
	if errors.Is(err, fs.ErrNotExist) {
		return creds, nil
	}
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read %s.", p.CredentialsFile).
			WithHint("Check that the file is owned by you and has mode 0600.")
	}
	if err := yaml.Unmarshal(data, creds); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to parse %s.", p.CredentialsFile)
	}
	return creds, nil
}

// SaveCredentials writes credentials.yaml with mode 0600.
func SaveCredentials(p Paths, creds *Credentials) error {
	return writeYAML(p.Dir, p.CredentialsFile, creds, 0o600)
}

// DNSSecrets returns the secret option block for a DNS provider (never nil).
func (c *Credentials) DNSSecrets(provider string) ProviderOptions {
	if opts, ok := c.DNS[provider]; ok && opts != nil {
		return opts
	}
	return ProviderOptions{}
}

// Profile returns the DB profile with the given name, or nil.
func (c *Credentials) Profile(name string) *DBProfile {
	for i := range c.DBProfiles {
		if c.DBProfiles[i].Name == name {
			return &c.DBProfiles[i]
		}
	}
	return nil
}

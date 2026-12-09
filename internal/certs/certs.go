// Package certs is the Let's Encrypt / certbot dashboard: it reads
// /etc/letsencrypt/live/* through priv, parses the certificates with
// crypto/x509, maps them to vhosts by ssl_certificate path, and runs certbot
// issue/renew/delete through priv.
//
// certs imports webserver (Site), priv, system, config, progress and apperr.
package certs

import (
	"context"
	"time"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/webserver"
)

// LiveDir is where certbot keeps the current certificate of each lineage.
const LiveDir = "/etc/letsencrypt/live"

// ExpiringDays is the threshold for StatusExpiring.
const ExpiringDays = 21

// Cert statuses.
const (
	StatusValid    = "valid"
	StatusExpiring = "expiring" // fewer than ExpiringDays left
	StatusExpired  = "expired"
	StatusInvalid  = "invalid" // unreadable or unparsable
)

// Cert is one certbot lineage.
type Cert struct {
	Name      string    `json:"name"`    // lineage directory name, e.g. "example.com"
	Domains   []string  `json:"domains"` // SANs
	Issuer    string    `json:"issuer"`  // issuer CN/O, e.g. "R11"
	Serial    string    `json:"serial"`  // hex
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	DaysLeft  int       `json:"days_left"` // negative when expired
	Status    string    `json:"status"`    // Status* constant
	Staging   bool      `json:"staging"`   // issued by a staging/test CA

	Path    string `json:"path"`     // fullchain.pem
	KeyPath string `json:"key_path"` // privkey.pem

	Sites []string `json:"sites"`           // names of vhosts whose ssl_certificate points into this lineage
	Error string   `json:"error,omitempty"` // why Status is invalid
}

// SiteCert is the cert state of one site (for `site list --certs` and `cert status SITE`).
type SiteCert struct {
	Site     string `json:"site"`
	SSL      bool   `json:"ssl"`
	Cert     *Cert  `json:"cert,omitempty"` // nil when the site has no certbot cert
	External bool   `json:"external"`       // ssl_certificate points outside LiveDir
}

// IssueRequest asks certbot for a certificate.
type IssueRequest struct {
	Site    string   `json:"site"`              // vhost name; its Domains() are used when Domains is empty
	Domains []string `json:"domains,omitempty"` // explicit -d list
	Method  string   `json:"method,omitempty"`  // "nginx" | "webroot"; "" = config.Certbot.Method
	Webroot string   `json:"webroot,omitempty"` // for webroot; "" = the site's root
	Email   string   `json:"email,omitempty"`   // "" = config.Certbot.Email; still "" = fails with BadArgs and a hint
	Staging bool     `json:"staging,omitempty"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Server  string   `json:"server,omitempty"` // ACME directory URL (--server), for Pebble in e2e tests
}

// RenewTimer describes the automatic renewal setup.
type RenewTimer struct {
	Found  bool   `json:"found"`
	Kind   string `json:"kind"` // "systemd" | "snap" | "cron" | ""
	Unit   string `json:"unit"` // timer unit or cron file
	Active bool   `json:"active"`
}

// Service is the certs API.
type Service struct {
	cfg    *config.Config
	exec   priv.Executor
	server webserver.Server
	os     system.OSInfo
}

// NewService creates the certs service.
func NewService(cfg *config.Config, exec priv.Executor, server webserver.Server, os system.OSInfo) *Service {
	return &Service{cfg: cfg, exec: exec, server: server, os: os}
}

// Installed reports whether certbot is installed; the hint is the install command when it is not.
func (s *Service) Installed() (bool, string) {
	// TODO(builder): system.CheckDep("certbot").
	panic("not implemented")
}

// List returns every lineage with its mapped sites, sorted by DaysLeft ascending.
func (s *Service) List(ctx context.Context) ([]Cert, error) {
	// TODO(builder)
	panic("not implemented")
}

// Sites returns the cert state for every site (site "" = all) or one site.
func (s *Service) Sites(ctx context.Context, site string) ([]SiteCert, error) {
	// TODO(builder)
	panic("not implemented")
}

// Issue runs `certbot certonly|--nginx -n --agree-tos -m ... -d ...` via
// priv, streaming output to sink. Missing certbot is apperr.MissingDep.
func (s *Service) Issue(ctx context.Context, req IssueRequest, sink progress.Sink) (*Cert, error) {
	// TODO(builder)
	panic("not implemented")
}

// Renew runs `certbot renew` (name "" = all lineages, else --cert-name).
func (s *Service) Renew(ctx context.Context, name string, dryRun bool, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

// Delete runs `certbot delete --cert-name name -n`. Refuses (BadArgs) when an enabled site still references it.
func (s *Service) Delete(ctx context.Context, name string, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

// Timer reports the renewal timer.
func (s *Service) Timer(ctx context.Context) (*RenewTimer, error) {
	// TODO(builder)
	panic("not implemented")
}

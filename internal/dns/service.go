package dns

import (
	"context"

	"github.com/LucasionGS/webman/internal/config"
)

// CreateRequest creates or updates (upserts) a record by name and type.
type CreateRequest struct {
	Name    string `json:"name"`              // FQDN; the zone is found by longest suffix match
	Type    string `json:"type,omitempty"`    // "" = A (AAAA when Content is IPv6)
	Content string `json:"content,omitempty"` // "" = config.DNS.TargetIP, else the detected public IPv4
	TTL     int    `json:"ttl,omitempty"`     // 0 = config.DNS.TTL
	Proxied *bool  `json:"proxied,omitempty"` // nil = config.DNS.Proxied (ignored when the provider can't proxy)
}

// ChangeResult reports what an upsert/delete did.
type ChangeResult struct {
	Action string  `json:"action"` // "created" | "updated" | "unchanged" | "deleted"
	Record *Record `json:"record"`
}

// Service is the DNS API used by cli, tui, api and app workflows.
type Service struct {
	cfg   *config.Config
	creds *config.Credentials
	// provider is built lazily on first use so a missing token only fails DNS commands.
	provider Provider
}

// NewService creates the DNS service.
func NewService(cfg *config.Config, creds *config.Credentials) *Service {
	return &Service{cfg: cfg, creds: creds}
}

// Enabled reports whether a provider is configured (config.DNS.Provider != "").
func (s *Service) Enabled() bool { return s.cfg.DNS.Provider != "" }

// Provider returns the configured provider, opening it on first use.
// Not configured is apperr.BadArgs with the hint to run `webman config set dns.provider cloudflare`.
func (s *Service) Provider() (Provider, error) {
	// TODO(builder): Open(cfg.DNS.Provider, cfg.DNS.Providers[name], creds.DNSSecrets(name)); cache.
	panic("not implemented")
}

// Capabilities returns the configured provider's capabilities (zero value when not configured).
func (s *Service) Capabilities() Capabilities {
	// TODO(builder)
	panic("not implemented")
}

// Verify checks the configured credentials.
func (s *Service) Verify(ctx context.Context) (string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Zones lists zones.
func (s *Service) Zones(ctx context.Context) ([]Zone, error) {
	// TODO(builder)
	panic("not implemented")
}

// ZoneFor finds the zone owning a FQDN by longest suffix match. No match is apperr.BadArgs.
func (s *Service) ZoneFor(ctx context.Context, name string) (*Zone, error) {
	// TODO(builder)
	panic("not implemented")
}

// List lists records of a zone (zone "" = all zones).
func (s *Service) List(ctx context.Context, zone string) ([]Record, error) {
	// TODO(builder)
	panic("not implemented")
}

// Upsert creates the record or updates the existing one with the same name and type.
func (s *Service) Upsert(ctx context.Context, req CreateRequest) (*ChangeResult, error) {
	// TODO(builder)
	panic("not implemented")
}

// Delete deletes records by name (type "" = A, AAAA and CNAME records with that name).
func (s *Service) Delete(ctx context.Context, name, typ string) ([]ChangeResult, error) {
	// TODO(builder)
	panic("not implemented")
}

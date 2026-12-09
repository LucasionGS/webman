// Package cloudflare is the Cloudflare dns.Provider over the v4 REST API
// with net/http. It registers itself as "cloudflare"; app blank-imports it.
//
// Secrets (credentials.yaml `dns.cloudflare`): api_token (Zone:Read + DNS:Edit).
// Options (config.yaml `dns.providers.cloudflare`): api_url (default
// https://api.cloudflare.com/client/v4, overridable for tests).
package cloudflare

import (
	"context"
	"net/http"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/dns"
)

// Name is the registry name.
const Name = "cloudflare"

// DefaultAPIURL is the Cloudflare v4 API base.
const DefaultAPIURL = "https://api.cloudflare.com/client/v4"

func init() {
	dns.Register(dns.ProviderInfo{
		Name:        Name,
		Description: "Cloudflare DNS (API token with Zone:Read and DNS:Edit)",
		SecretKeys:  []string{"api_token"},
		OptionKeys:  []string{"api_url"},
	}, New)
}

// Provider is the Cloudflare implementation.
type Provider struct {
	token  string
	apiURL string
	http   *http.Client
}

var _ dns.Provider = (*Provider)(nil)

// New is the dns.Factory. A missing api_token is apperr.BadArgs with the hint
// to add it to credentials.yaml under dns.cloudflare.api_token.
func New(options, secrets config.ProviderOptions) (dns.Provider, error) {
	// TODO(builder)
	panic("not implemented")
}

// Name implements dns.Provider.
func (p *Provider) Name() string { return Name }

// Capabilities implements dns.Provider.
func (p *Provider) Capabilities() dns.Capabilities {
	return dns.Capabilities{
		Proxied:  true,
		Comments: true,
		Types:    []string{dns.TypeA, dns.TypeAAAA, dns.TypeCNAME, dns.TypeTXT},
		MinTTL:   60,
		AutoTTL:  true,
	}
}

// Verify implements dns.Provider (GET /user/tokens/verify).
func (p *Provider) Verify(ctx context.Context) (string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Zones implements dns.Provider (GET /zones, paginated).
func (p *Provider) Zones(ctx context.Context) ([]dns.Zone, error) {
	// TODO(builder)
	panic("not implemented")
}

// Records implements dns.Provider (GET /zones/:id/dns_records, paginated).
func (p *Provider) Records(ctx context.Context, zone dns.Zone) ([]dns.Record, error) {
	// TODO(builder)
	panic("not implemented")
}

// Create implements dns.Provider (POST /zones/:id/dns_records).
func (p *Provider) Create(ctx context.Context, zone dns.Zone, r dns.Record) (*dns.Record, error) {
	// TODO(builder)
	panic("not implemented")
}

// Update implements dns.Provider (PUT /zones/:id/dns_records/:rid).
func (p *Provider) Update(ctx context.Context, zone dns.Zone, r dns.Record) (*dns.Record, error) {
	// TODO(builder)
	panic("not implemented")
}

// Delete implements dns.Provider (DELETE /zones/:id/dns_records/:rid).
func (p *Provider) Delete(ctx context.Context, zone dns.Zone, id string) error {
	// TODO(builder)
	panic("not implemented")
}

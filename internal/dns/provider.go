// Package dns is the provider-neutral DNS service. Providers implement
// Provider in their own subpackage (dns/cloudflare) and register a Factory
// in init(); app blank-imports each provider package. cli, tui, app and api
// only ever see dns.Service, dns.Record, dns.Zone and dns.Capabilities.
//
// dns imports config, system, apperr. Provider packages import dns and stdlib only.
package dns

import (
	"context"
	"sort"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
)

// Record types webman manages.
const (
	TypeA     = "A"
	TypeAAAA  = "AAAA"
	TypeCNAME = "CNAME"
	TypeTXT   = "TXT"
)

// Zone is a DNS zone (domain) at the provider.
type Zone struct {
	ID     string `json:"id"`     // provider's zone ID
	Name   string `json:"name"`   // apex, e.g. "example.com"
	Status string `json:"status"` // provider-specific, e.g. "active"
}

// Record is one DNS record.
type Record struct {
	ID      string `json:"id"`      // provider's record ID; "" for new records
	Zone    string `json:"zone"`    // zone name
	Type    string `json:"type"`    // Type* constant
	Name    string `json:"name"`    // fully qualified, e.g. "www.example.com"
	Content string `json:"content"` // IP, target hostname or text
	TTL     int    `json:"ttl"`     // seconds; 1 = automatic
	// Proxied is the provider's proxy/CDN flag. nil = not applicable (provider lacks Capabilities.Proxied, or record type can't be proxied).
	Proxied *bool  `json:"proxied,omitempty"`
	Comment string `json:"comment,omitempty"` // only when Capabilities.Comments
}

// Capabilities tells callers which optional features a provider supports,
// so the CLI/TUI can hide flags and columns that don't apply.
type Capabilities struct {
	Proxied  bool     `json:"proxied"`  // supports a proxy/CDN flag per record
	Comments bool     `json:"comments"` // supports record comments
	Types    []string `json:"types"`    // record types it can manage
	MinTTL   int      `json:"min_ttl"`  // smallest non-automatic TTL
	AutoTTL  bool     `json:"auto_ttl"` // TTL 1 means automatic
}

// Provider is one DNS backend. Implementations must be safe for concurrent use.
// Errors: bad credentials are apperr.BadArgs with a hint naming the credentials key; API failures are apperr.General with the provider's message.
type Provider interface {
	// Name is the registry name, e.g. "cloudflare".
	Name() string
	// Capabilities reports optional features.
	Capabilities() Capabilities
	// Verify checks the credentials and returns a short description of the account/token.
	Verify(ctx context.Context) (string, error)
	// Zones lists the zones the credentials can manage.
	Zones(ctx context.Context) ([]Zone, error)
	// Records lists records in a zone.
	Records(ctx context.Context, zone Zone) ([]Record, error)
	// Create creates a record and returns it with its ID.
	Create(ctx context.Context, zone Zone, r Record) (*Record, error)
	// Update replaces the record with r.ID.
	Update(ctx context.Context, zone Zone, r Record) (*Record, error)
	// Delete deletes a record by ID.
	Delete(ctx context.Context, zone Zone, id string) error
}

// Factory builds a provider from its non-secret options (config.DNS.Providers[name])
// and secrets (credentials.DNS[name]). Missing required keys are apperr.BadArgs.
type Factory func(options, secrets config.ProviderOptions) (Provider, error)

// ProviderInfo describes a registered provider for help text and the TUI settings view.
type ProviderInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	SecretKeys  []string `json:"secret_keys"` // credentials.yaml keys, e.g. ["api_token"]
	OptionKeys  []string `json:"option_keys"` // config.yaml keys
}

type registration struct {
	info    ProviderInfo
	factory Factory
}

var (
	registryMu sync.RWMutex
	registry   = map[string]registration{}
)

// Register adds a provider. Called from the provider package's init(). Panics on duplicate names.
func Register(info ProviderInfo, f Factory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[info.Name]; dup {
		panic("dns: provider registered twice: " + info.Name)
	}
	registry[info.Name] = registration{info: info, factory: f}
}

// Providers lists registered providers sorted by name.
func Providers() []ProviderInfo {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]ProviderInfo, 0, len(registry))
	for _, r := range registry {
		out = append(out, r.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Open builds the provider named name. Unknown names are apperr.BadArgs listing the registered ones.
func Open(name string, options, secrets config.ProviderOptions) (Provider, error) {
	registryMu.RLock()
	r, ok := registry[name]
	registryMu.RUnlock()
	if !ok {
		return nil, apperr.BadArg("Unknown DNS provider: %q.", name).
			WithHint("Set dns.provider to one of the registered providers with `webman config set dns.provider <name>`.")
	}
	return r.factory(options, secrets)
}

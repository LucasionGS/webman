package dns

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/system"
)

// CreateRequest creates or updates (upserts) a record by name and type.
type CreateRequest struct {
	Name    string `json:"name"`              // FQDN; the zone is found by longest suffix match
	Type    string `json:"type,omitempty"`    // "" = A (AAAA when Content is IPv6)
	Content string `json:"content,omitempty"` // "" = config.DNS.TargetIP, else the detected public IPv4
	TTL     int    `json:"ttl,omitempty"`     // 0 = config.DNS.TTL
	Proxied *bool  `json:"proxied,omitempty"` // nil = config.DNS.Proxied (ignored when the provider can't proxy)
	// Replace allows an upsert to take over several existing records of the same name and type: the first
	// is updated and the others are deleted. Without it, more than one existing record is refused.
	Replace bool `json:"replace,omitempty"`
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
	mu       sync.Mutex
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.provider != nil {
		return s.provider, nil
	}
	name := s.cfg.DNS.Provider
	if name == "" {
		return nil, apperr.BadArg("No DNS provider is configured.").
			WithHint("Set one with `webman config set dns.provider cloudflare`.")
	}
	p, err := Open(name, s.cfg.DNS.Providers[name], s.creds.DNSSecrets(name))
	if err != nil {
		return nil, err
	}
	s.provider = p
	return p, nil
}

// Capabilities returns the configured provider's capabilities (zero value when not configured).
func (s *Service) Capabilities() Capabilities {
	p, err := s.Provider()
	if err != nil {
		return Capabilities{}
	}
	return p.Capabilities()
}

// Verify checks the configured credentials.
func (s *Service) Verify(ctx context.Context) (string, error) {
	p, err := s.Provider()
	if err != nil {
		return "", err
	}
	return p.Verify(ctx)
}

// Zones lists zones.
func (s *Service) Zones(ctx context.Context) ([]Zone, error) {
	p, err := s.Provider()
	if err != nil {
		return nil, err
	}
	zones, err := p.Zones(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(zones, func(i, j int) bool { return zones[i].Name < zones[j].Name })
	if zones == nil {
		zones = []Zone{}
	}
	return zones, nil
}

// normalizeName lowercases a DNS name and drops a trailing dot.
func normalizeName(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

// matchZone returns the zone with the longest name that is name or a parent of it.
func matchZone(zones []Zone, name string) *Zone {
	name = normalizeName(name)
	var best *Zone
	for i := range zones {
		zn := normalizeName(zones[i].Name)
		if (name == zn || strings.HasSuffix(name, "."+zn)) && (best == nil || len(zn) > len(normalizeName(best.Name))) {
			best = &zones[i]
		}
	}
	return best
}

// ZoneFor finds the zone owning a FQDN by longest suffix match. No match is apperr.BadArgs.
func (s *Service) ZoneFor(ctx context.Context, name string) (*Zone, error) {
	zones, err := s.Zones(ctx)
	if err != nil {
		return nil, err
	}
	if z := matchZone(zones, name); z != nil {
		return z, nil
	}
	names := make([]string, len(zones))
	for i, z := range zones {
		names[i] = z.Name
	}
	e := apperr.BadArg("No DNS zone matches %s.", name)
	if len(names) == 0 {
		return nil, e.WithHint("The configured credentials can't see any zones.")
	}
	return nil, e.WithHint("Available zones: %s.", strings.Join(names, ", "))
}

// List lists records of a zone (zone "" = all zones).
func (s *Service) List(ctx context.Context, zone string) ([]Record, error) {
	p, err := s.Provider()
	if err != nil {
		return nil, err
	}
	zones, err := s.Zones(ctx)
	if err != nil {
		return nil, err
	}
	if zone != "" {
		want := normalizeName(zone)
		var found []Zone
		for _, z := range zones {
			if normalizeName(z.Name) == want {
				found = append(found, z)
			}
		}
		if len(found) == 0 {
			return nil, apperr.BadArg("Zone not found: %s.", zone).WithHint("List the zones with `webman dns list`.")
		}
		zones = found
	}
	out := []Record{}
	for _, z := range zones {
		recs, err := p.Records(ctx, z)
		if err != nil {
			return nil, err
		}
		for _, r := range recs {
			r.Zone = z.Name
			out = append(out, r)
		}
	}
	return out, nil
}

// supportsType reports whether the capabilities list the type.
func (c Capabilities) supportsType(typ string) bool {
	for _, t := range c.Types {
		if t == typ {
			return true
		}
	}
	return false
}

// proxiable reports whether a record type can carry the proxied flag.
func proxiable(typ string) bool {
	return typ == TypeA || typ == TypeAAAA || typ == TypeCNAME
}

// resolveCreate fills the defaults of a request and validates it against the provider's capabilities.
func (s *Service) resolveCreate(ctx context.Context, caps Capabilities, req CreateRequest) (Record, error) {
	r := Record{Name: normalizeName(req.Name), Type: strings.ToUpper(req.Type), Content: strings.TrimSpace(req.Content)}
	if r.Name == "" {
		return r, apperr.BadArg("A record name is required.").WithUsage()
	}

	// Content and type
	if r.Content == "" && (r.Type == "" || r.Type == TypeA || r.Type == TypeAAAA) {
		r.Content = s.cfg.DNS.TargetIP
		if r.Content == "" {
			ip, err := system.PublicIPv4(ctx)
			if err != nil {
				return r, apperr.Wrap(apperr.General, err, "Could not detect this server's public IP address.").
					WithHint("Pass the address with --ip, or set one with `webman config set dns.target_ip <ip>`.")
			}
			r.Content = ip.String()
		}
	}
	if r.Type == "" {
		r.Type = TypeA
		if ip := net.ParseIP(r.Content); ip != nil && ip.To4() == nil {
			r.Type = TypeAAAA
		}
	}
	if !caps.supportsType(r.Type) {
		return r, apperr.BadArg("The DNS provider can't manage %s records.", r.Type).
			WithHint("Supported types: %s.", strings.Join(caps.Types, ", "))
	}
	switch ip := net.ParseIP(r.Content); r.Type {
	case TypeA:
		if ip == nil || ip.To4() == nil {
			return r, apperr.BadArg("%q is not an IPv4 address (needed for an A record).", r.Content)
		}
	case TypeAAAA:
		if ip == nil || ip.To4() != nil {
			return r, apperr.BadArg("%q is not an IPv6 address (needed for an AAAA record).", r.Content)
		}
	default:
		if r.Content == "" {
			return r, apperr.BadArg("A %s record needs content.", r.Type).WithHint("Pass it with --content.")
		}
	}

	// TTL
	r.TTL = req.TTL
	if r.TTL == 0 {
		r.TTL = s.cfg.DNS.TTL
	}
	if r.TTL < 0 {
		return r, apperr.BadArg("Invalid TTL: %d.", r.TTL)
	}
	if r.TTL == 0 || (r.TTL == 1 && !caps.AutoTTL) {
		r.TTL = 1
		if !caps.AutoTTL {
			r.TTL = max(caps.MinTTL, 1)
		}
	}
	if r.TTL != 1 && r.TTL < caps.MinTTL {
		return r, apperr.BadArg("The TTL must be at least %d seconds (or 1 for automatic).", caps.MinTTL)
	}

	// Proxied
	if req.Proxied != nil && *req.Proxied && !caps.Proxied {
		return r, apperr.BadArg("The DNS provider doesn't support proxied records.").
			WithHint("Leave out --proxied.")
	}
	if caps.Proxied && proxiable(r.Type) {
		proxied := s.cfg.DNS.Proxied
		if req.Proxied != nil {
			proxied = *req.Proxied
		}
		r.Proxied = &proxied
		if proxied && caps.AutoTTL {
			r.TTL = 1 // proxied records are always automatic
		}
	}
	return r, nil
}

// lookup resolves a request: the provider, the record to write, its zone and the existing records of the same name and type.
func (s *Service) lookup(ctx context.Context, req CreateRequest) (Provider, Record, *Zone, []Record, error) {
	p, err := s.Provider()
	if err != nil {
		return nil, Record{}, nil, nil, err
	}
	want, err := s.resolveCreate(ctx, p.Capabilities(), req)
	if err != nil {
		return nil, want, nil, nil, err
	}
	zone, err := s.ZoneFor(ctx, want.Name)
	if err != nil {
		return nil, want, nil, nil, err
	}
	want.Zone = zone.Name
	all, err := p.Records(ctx, *zone)
	if err != nil {
		return nil, want, nil, nil, err
	}
	var existing []Record
	for _, cur := range all {
		if normalizeName(cur.Name) == want.Name && cur.Type == want.Type {
			cur.Zone = zone.Name
			existing = append(existing, cur)
		}
	}
	return p, want, zone, existing, nil
}

// Conflicts returns the existing records of the request's name and type whose content differs from what
// Upsert would write, so a caller can refuse before overwriting something that points elsewhere.
func (s *Service) Conflicts(ctx context.Context, req CreateRequest) ([]Record, error) {
	_, want, _, existing, err := s.lookup(ctx, req)
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, cur := range existing {
		if !strings.EqualFold(cur.Content, want.Content) {
			out = append(out, cur)
		}
	}
	return out, nil
}

// describe is "A app.example.com -> 1.2.3.4".
func describe(r Record) string { return fmt.Sprintf("%s %s -> %s", r.Type, r.Name, r.Content) }

// Upsert creates the record or updates the existing one with the same name and type.
// More than one existing record of that name and type is apperr.BadArgs unless req.Replace is set.
func (s *Service) Upsert(ctx context.Context, req CreateRequest) (*ChangeResult, error) {
	p, want, zone, existing, err := s.lookup(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(existing) > 1 && !req.Replace {
		lines := make([]string, len(existing))
		for i, r := range existing {
			lines[i] = describe(r)
		}
		return nil, apperr.BadArg("%s has %d %s records, so it's unclear which one to change: %s.", want.Name, len(existing), want.Type, strings.Join(lines, "; ")).
			WithHint("Delete the extra records, or replace all of them with --replace.")
	}
	if len(existing) > 0 {
		cur := existing[0]
		if len(existing) == 1 && sameRecord(cur, want) {
			return &ChangeResult{Action: "unchanged", Record: &cur}, nil
		}
		want.ID, want.Comment = cur.ID, cur.Comment
		if want.Proxied == nil {
			want.Proxied = cur.Proxied
		}
		updated, err := p.Update(ctx, *zone, want)
		if err != nil {
			return nil, err
		}
		updated.Zone = zone.Name
		for _, extra := range existing[1:] {
			if err := p.Delete(ctx, *zone, extra.ID); err != nil {
				return nil, fmt.Errorf("deleting the extra record %s: %w", describe(extra), err)
			}
		}
		return &ChangeResult{Action: "updated", Record: updated}, nil
	}
	created, err := p.Create(ctx, *zone, want)
	if err != nil {
		return nil, err
	}
	created.Zone = zone.Name
	return &ChangeResult{Action: "created", Record: created}, nil
}

// sameRecord reports whether cur already satisfies want (the proxied flag only counts when want sets it).
func sameRecord(cur, want Record) bool {
	if !strings.EqualFold(cur.Content, want.Content) || cur.TTL != want.TTL {
		return false
	}
	if want.Proxied != nil && (cur.Proxied == nil || *cur.Proxied != *want.Proxied) {
		return false
	}
	return true
}

// Find returns the records named name in its zone. typ "" matches A, AAAA and CNAME records.
func (s *Service) Find(ctx context.Context, name, typ string) ([]Record, *Zone, error) {
	p, err := s.Provider()
	if err != nil {
		return nil, nil, err
	}
	name, typ = normalizeName(name), strings.ToUpper(typ)
	if typ != "" && !p.Capabilities().supportsType(typ) {
		return nil, nil, apperr.BadArg("The DNS provider can't manage %s records.", typ)
	}
	zone, err := s.ZoneFor(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	recs, err := p.Records(ctx, *zone)
	if err != nil {
		return nil, nil, err
	}
	var out []Record
	for _, r := range recs {
		if normalizeName(r.Name) != name {
			continue
		}
		if typ == r.Type || (typ == "" && (r.Type == TypeA || r.Type == TypeAAAA || r.Type == TypeCNAME)) {
			r.Zone = zone.Name
			out = append(out, r)
		}
	}
	return out, zone, nil
}

// Delete deletes records by name (type "" = A, AAAA and CNAME records with that name).
func (s *Service) Delete(ctx context.Context, name, typ string) ([]ChangeResult, error) {
	p, err := s.Provider()
	if err != nil {
		return nil, err
	}
	recs, zone, err := s.Find(ctx, name, typ)
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		what := "A, AAAA or CNAME"
		if typ != "" {
			what = strings.ToUpper(typ)
		}
		return nil, apperr.BadArg("No %s record named %s.", what, name).WithHint("List the records with `webman dns list %s`.", zone.Name)
	}
	results := make([]ChangeResult, 0, len(recs))
	for _, r := range recs {
		if err := p.Delete(ctx, *zone, r.ID); err != nil {
			return results, fmt.Errorf("deleting %s %s: %w", r.Type, r.Name, err)
		}
		results = append(results, ChangeResult{Action: "deleted", Record: &r})
	}
	return results, nil
}

package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/dns"
)

// registerDNS registers the dns area. Methods: dns.providers, dns.verify, dns.zones, dns.list, dns.upsert, dns.delete.
func registerDNS(r *Registry, a *app.App) {
	Register(r, "dns.providers", "List the registered DNS providers.", Options{}, func(ctx context.Context, p None) ([]dns.ProviderInfo, error) {
		return dns.Providers(), nil
	})
	Register(r, "dns.verify", "Check the configured DNS provider's credentials.", Options{}, func(ctx context.Context, p None) (*DNSVerifyResult, error) {
		msg, err := a.DNS.Verify(ctx)
		if err != nil {
			return nil, err
		}
		return &DNSVerifyResult{Provider: a.Config.DNS.Provider, Message: msg}, nil
	})
	Register(r, "dns.zones", "List the zones the credentials can manage.", Options{}, func(ctx context.Context, p None) ([]dns.Zone, error) {
		return a.DNS.Zones(ctx)
	})
	Register(r, "dns.list", "List the records of a zone (all zones when zone is empty).", Options{}, func(ctx context.Context, p DNSListParams) ([]dns.Record, error) {
		return a.DNS.List(ctx, p.Zone)
	})
	Register(r, "dns.upsert", "Create a record, or update the one with the same name and type.", Options{Mutating: true}, func(ctx context.Context, p dns.CreateRequest) (*dns.ChangeResult, error) {
		return a.DNS.Upsert(ctx, p)
	})
	Register(r, "dns.delete", "Delete the records with a name (type empty = A, AAAA and CNAME).", Options{Mutating: true}, func(ctx context.Context, p DNSDeleteParams) ([]dns.ChangeResult, error) {
		res, err := a.DNS.Delete(ctx, p.Name, p.Type)
		if res == nil {
			res = []dns.ChangeResult{}
		}
		return res, err
	})
}

// DNSListParams are the params of dns.list.
type DNSListParams struct {
	Zone string `json:"zone,omitempty"`
}

// DNSDeleteParams are the params of dns.delete.
type DNSDeleteParams struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// DNSVerifyResult is the result of dns.verify.
type DNSVerifyResult struct {
	Provider string `json:"provider"`
	Message  string `json:"message"`
}

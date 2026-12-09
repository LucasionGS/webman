// Package cloudflare is the Cloudflare dns.Provider over the v4 REST API
// with net/http. It registers itself as "cloudflare"; app blank-imports it.
//
// Secrets (credentials.yaml `dns.cloudflare`): api_token (Zone:Read + DNS:Edit).
// Options (config.yaml `dns.providers.cloudflare`): api_url (default
// https://api.cloudflare.com/client/v4, overridable for tests) and
// account_id (set it to verify an account-owned token).
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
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
		OptionKeys:  []string{"api_url", "account_id"},
	}, New)
}

// Provider is the Cloudflare implementation.
type Provider struct {
	token     string
	apiURL    string
	accountID string // "" = verify as a user token
	http      *http.Client
}

var _ dns.Provider = (*Provider)(nil)

// New is the dns.Factory. A missing api_token is apperr.BadArgs with the hint
// to add it to credentials.yaml under dns.cloudflare.api_token.
func New(options, secrets config.ProviderOptions) (dns.Provider, error) {
	token := strings.TrimSpace(secrets["api_token"])
	if token == "" {
		return nil, apperr.BadArg("No Cloudflare API token is configured.").
			WithHint("Add `dns: { cloudflare: { api_token: <token> } }` to credentials.yaml. Create the token with Zone:Read and DNS:Edit permissions.")
	}
	apiURL := strings.TrimRight(strings.TrimSpace(options["api_url"]), "/")
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}
	return &Provider{
		token:     token,
		apiURL:    apiURL,
		accountID: strings.TrimSpace(options["account_id"]),
		http:      &http.Client{Timeout: 30 * time.Second},
	}, nil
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

// Verify implements dns.Provider (GET /user/tokens/verify, or /accounts/:id/tokens/verify with the account_id option).
func (p *Provider) Verify(ctx context.Context) (string, error) {
	path := "/user/tokens/verify"
	if p.accountID != "" {
		path = "/accounts/" + url.PathEscape(p.accountID) + "/tokens/verify"
	}
	var res struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if _, err := p.do(ctx, http.MethodGet, path, nil, nil, &res); err != nil {
		return "", err
	}
	if res.Status != "active" {
		return "", apperr.BadArg("The Cloudflare API token is %s.", res.Status).
			WithHint("Create a new token with Zone:Read and DNS:Edit permissions.")
	}
	return fmt.Sprintf("Cloudflare API token %s is %s", res.ID, res.Status), nil
}

// zoneJSON is a zone in API responses.
type zoneJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Zones implements dns.Provider (GET /zones, paginated).
func (p *Provider) Zones(ctx context.Context) ([]dns.Zone, error) {
	var out []dns.Zone
	err := p.paged(ctx, "/zones", 50, func(raw json.RawMessage) error {
		var zs []zoneJSON
		if err := json.Unmarshal(raw, &zs); err != nil {
			return err
		}
		for _, z := range zs {
			out = append(out, dns.Zone{ID: z.ID, Name: z.Name, Status: z.Status})
		}
		return nil
	})
	return out, err
}

// recordJSON is a DNS record in API requests and responses.
type recordJSON struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied *bool  `json:"proxied,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// toRecord converts an API record. The proxied flag only applies to the types Cloudflare can proxy.
func (r recordJSON) toRecord(zone dns.Zone) dns.Record {
	rec := dns.Record{ID: r.ID, Zone: zone.Name, Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL, Comment: r.Comment}
	if r.Type == dns.TypeA || r.Type == dns.TypeAAAA || r.Type == dns.TypeCNAME {
		proxied := r.Proxied != nil && *r.Proxied
		rec.Proxied = &proxied
	}
	return rec
}

// fromRecord converts a record to the request body.
func fromRecord(r dns.Record) recordJSON {
	body := recordJSON{Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL, Comment: r.Comment}
	if r.Proxied != nil && (r.Type == dns.TypeA || r.Type == dns.TypeAAAA || r.Type == dns.TypeCNAME) {
		body.Proxied = r.Proxied
	}
	return body
}

// Records implements dns.Provider (GET /zones/:id/dns_records, paginated).
func (p *Provider) Records(ctx context.Context, zone dns.Zone) ([]dns.Record, error) {
	var out []dns.Record
	err := p.paged(ctx, p.recordsPath(zone, ""), 100, func(raw json.RawMessage) error {
		var rs []recordJSON
		if err := json.Unmarshal(raw, &rs); err != nil {
			return err
		}
		for _, r := range rs {
			out = append(out, r.toRecord(zone))
		}
		return nil
	})
	return out, err
}

// recordsPath is /zones/:id/dns_records[/:rid].
func (p *Provider) recordsPath(zone dns.Zone, id string) string {
	path := "/zones/" + url.PathEscape(zone.ID) + "/dns_records"
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	return path
}

// Create implements dns.Provider (POST /zones/:id/dns_records).
func (p *Provider) Create(ctx context.Context, zone dns.Zone, r dns.Record) (*dns.Record, error) {
	var res recordJSON
	if _, err := p.do(ctx, http.MethodPost, p.recordsPath(zone, ""), nil, fromRecord(r), &res); err != nil {
		return nil, err
	}
	rec := res.toRecord(zone)
	return &rec, nil
}

// Update implements dns.Provider (PUT /zones/:id/dns_records/:rid).
func (p *Provider) Update(ctx context.Context, zone dns.Zone, r dns.Record) (*dns.Record, error) {
	if r.ID == "" {
		return nil, apperr.Failed("Can't update a Cloudflare record without its ID.")
	}
	var res recordJSON
	if _, err := p.do(ctx, http.MethodPut, p.recordsPath(zone, r.ID), nil, fromRecord(r), &res); err != nil {
		return nil, err
	}
	rec := res.toRecord(zone)
	return &rec, nil
}

// Delete implements dns.Provider (DELETE /zones/:id/dns_records/:rid).
func (p *Provider) Delete(ctx context.Context, zone dns.Zone, id string) error {
	if id == "" {
		return apperr.Failed("Can't delete a Cloudflare record without its ID.")
	}
	_, err := p.do(ctx, http.MethodDelete, p.recordsPath(zone, id), nil, nil, nil)
	return err
}

// envelope is the common response wrapper of the Cloudflare API.
type envelope struct {
	Success bool            `json:"success"`
	Errors  []apiError      `json:"errors"`
	Result  json.RawMessage `json:"result"`
	Info    struct {
		Page       int `json:"page"`
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

// apiError is one entry of `errors`.
type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// maxPages bounds pagination so a misbehaving server can't loop forever.
const maxPages = 1000

// paged GETs every page of a list endpoint and hands each page's `result` to fn.
func (p *Provider) paged(ctx context.Context, path string, perPage int, fn func(json.RawMessage) error) error {
	for page := 1; page <= maxPages; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(perPage)}}
		env, err := p.do(ctx, http.MethodGet, path, q, nil, nil)
		if err != nil {
			return err
		}
		if err := fn(env.Result); err != nil {
			return apperr.Wrap(apperr.General, err, "Unexpected response from Cloudflare.")
		}
		if page >= env.Info.TotalPages {
			return nil
		}
	}
	return nil
}

// do sends one request and decodes the envelope; result (when not nil) receives `result`.
// Failed responses become errors carrying Cloudflare's own messages.
func (p *Provider) do(ctx context.Context, method, path string, query url.Values, body, result any) (*envelope, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, apperr.Wrap(apperr.General, err, "Failed to encode the Cloudflare request.")
		}
		reader = bytes.NewReader(data)
	}
	u := p.apiURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to build the Cloudflare request.")
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, apperr.Wrap(apperr.General, err, "Could not reach Cloudflare.").
			WithHint("Check the network connection (API: %s).", p.apiURL)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read the Cloudflare response.")
	}

	var env envelope
	decodeErr := json.Unmarshal(data, &env)
	if decodeErr != nil || !env.Success || resp.StatusCode >= 300 {
		return nil, p.failure(resp.StatusCode, &env, decodeErr)
	}
	if result != nil {
		if err := json.Unmarshal(env.Result, result); err != nil {
			return nil, apperr.Wrap(apperr.General, err, "Unexpected response from Cloudflare.")
		}
	}
	return &env, nil
}

// failure turns an unsuccessful response into an error with Cloudflare's messages.
func (p *Provider) failure(status int, env *envelope, decodeErr error) error {
	var msgs []string
	for _, e := range env.Errors {
		msgs = append(msgs, fmt.Sprintf("%s (code %d)", e.Message, e.Code))
	}
	msg := strings.Join(msgs, "; ")
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
		if decodeErr != nil {
			msg += " (the response was not JSON)"
		}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return apperr.BadArg("Cloudflare rejected the API token: %s.", msg).
			WithHint("Check dns.cloudflare.api_token in credentials.yaml. The token needs Zone:Read and DNS:Edit permissions.")
	}
	return apperr.Failed("Cloudflare: %s.", msg)
}

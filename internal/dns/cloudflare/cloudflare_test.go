package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/dns"
)

// These tests run against a MOCK of the Cloudflare v4 API (httptest.Server).
// No real token exists and the real API is never called.

const mockToken = "mock-token"

// mockAPI is a small in-memory imitation of the Cloudflare endpoints webman uses.
type mockAPI struct {
	mu       sync.Mutex
	zones    []map[string]any
	records  map[string][]map[string]any // zone ID → records
	nextID   int
	pageSize int      // the mock's own page size, to exercise pagination
	requests []string // "METHOD path"
	bodies   []map[string]any
}

func newMock() *mockAPI {
	m := &mockAPI{records: map[string][]map[string]any{}, pageSize: 2}
	for i, name := range []string{"example.com", "example.org", "example.net", "sub.example.com", "other.dev"} {
		m.zones = append(m.zones, map[string]any{"id": fmt.Sprintf("z%d", i+1), "name": name, "status": "active"})
	}
	m.records["z1"] = []map[string]any{
		{"id": "r1", "type": "A", "name": "example.com", "content": "1.2.3.4", "ttl": 1, "proxied": true},
		{"id": "r2", "type": "MX", "name": "example.com", "content": "mail.example.com", "ttl": 300, "proxied": false},
		{"id": "r3", "type": "A", "name": "a.example.com", "content": "1.2.3.4", "ttl": 120, "proxied": false, "comment": "kept"},
	}
	return m
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status, code int, msg string) {
	writeJSON(w, status, map[string]any{"success": false, "errors": []map[string]any{{"code": code, "message": msg}}, "result": nil})
}

// page slices items for ?page=N using the mock's page size.
func (m *mockAPI) page(r *http.Request, items []map[string]any) ([]map[string]any, map[string]any) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	total := (len(items) + m.pageSize - 1) / m.pageSize
	lo, hi := min((page-1)*m.pageSize, len(items)), min(page*m.pageSize, len(items))
	return items[lo:hi], map[string]any{"page": page, "per_page": m.pageSize, "total_pages": total, "count": hi - lo, "total_count": len(items)}
}

func (m *mockAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer "+mockToken {
		fail(w, http.StatusForbidden, 9109, "Invalid access token")
		return
	}
	var body map[string]any
	if r.Body != nil && (r.Method == http.MethodPost || r.Method == http.MethodPut) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.bodies = append(m.bodies, body)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/user/tokens/verify":
		writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": map[string]any{"id": "tok1", "status": "active"}})
	case r.URL.Path == "/accounts/acc1/tokens/verify":
		writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": map[string]any{"id": "tok2", "status": "disabled"}})
	case r.URL.Path == "/zones" && r.Method == http.MethodGet:
		items, info := m.page(r, m.zones)
		writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": items, "result_info": info})
	case len(parts) >= 3 && parts[0] == "zones" && parts[2] == "dns_records":
		m.records2(w, r, parts, body)
	default:
		fail(w, http.StatusNotFound, 7003, "No route for that URI")
	}
}

func (m *mockAPI) records2(w http.ResponseWriter, r *http.Request, parts []string, body map[string]any) {
	zone := parts[1]
	known := false
	for _, z := range m.zones {
		known = known || z["id"] == zone
	}
	if !known {
		fail(w, http.StatusNotFound, 7003, "Could not route to /zones/"+zone+", perhaps your object identifier is invalid?")
		return
	}
	switch {
	case len(parts) == 3 && r.Method == http.MethodGet:
		items, info := m.page(r, m.records[zone])
		writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": items, "result_info": info})
	case len(parts) == 3 && r.Method == http.MethodPost:
		if body["content"] == "bad" {
			fail(w, http.StatusBadRequest, 9005, "Content for A record is invalid. Must be a valid IPv4 address")
			return
		}
		m.nextID++
		body["id"] = fmt.Sprintf("new%d", m.nextID)
		if _, ok := body["proxied"]; !ok && (body["type"] == "A" || body["type"] == "AAAA" || body["type"] == "CNAME") {
			body["proxied"] = false
		}
		m.records[zone] = append(m.records[zone], body)
		writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": body})
	case len(parts) == 4 && r.Method == http.MethodPut:
		for i, rec := range m.records[zone] {
			if rec["id"] == parts[3] {
				body["id"] = parts[3]
				m.records[zone][i] = body
				writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": body})
				return
			}
		}
		fail(w, http.StatusNotFound, 81044, "Record does not exist.")
	case len(parts) == 4 && r.Method == http.MethodDelete:
		for i, rec := range m.records[zone] {
			if rec["id"] == parts[3] {
				m.records[zone] = append(m.records[zone][:i], m.records[zone][i+1:]...)
				writeJSON(w, 200, map[string]any{"success": true, "errors": []any{}, "result": map[string]any{"id": parts[3]}})
				return
			}
		}
		fail(w, http.StatusNotFound, 81044, "Record does not exist.")
	default:
		fail(w, http.StatusMethodNotAllowed, 7000, "Method not allowed")
	}
}

// open starts the mock and returns a provider pointed at it.
func open(t *testing.T, token string, extra config.ProviderOptions) (*mockAPI, dns.Provider) {
	t.Helper()
	m := newMock()
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	opts := config.ProviderOptions{"api_url": srv.URL + "/"} // trailing slash must be tolerated
	for k, v := range extra {
		opts[k] = v
	}
	p, err := New(opts, config.ProviderOptions{"api_token": token})
	if err != nil {
		t.Fatal(err)
	}
	return m, p
}

func TestNewRequiresToken(t *testing.T) {
	_, err := New(nil, config.ProviderOptions{})
	ae := apperr.As(err)
	if ae == nil || ae.Code != apperr.BadArgs || !strings.Contains(ae.Hint, "api_token") {
		t.Fatalf("want BadArgs naming api_token, got %v", err)
	}
}

func TestVerify(t *testing.T) {
	tests := []struct {
		name     string
		token    string
		extra    config.ProviderOptions
		wantErr  string
		wantCode apperr.Code
		wantOK   string
	}{
		{name: "user token", token: mockToken, wantOK: "tok1 is active"},
		{name: "account token inactive", token: mockToken, extra: config.ProviderOptions{"account_id": "acc1"}, wantErr: "disabled", wantCode: apperr.BadArgs},
		{name: "bad token", token: "wrong", wantErr: "Invalid access token", wantCode: apperr.BadArgs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, p := open(t, tt.token, tt.extra)
			got, err := p.Verify(context.Background())
			if tt.wantErr == "" {
				if err != nil || !strings.Contains(got, tt.wantOK) {
					t.Fatalf("got %q, %v", got, err)
				}
				return
			}
			ae := apperr.As(err)
			if ae == nil || ae.Code != tt.wantCode || !strings.Contains(ae.Message, tt.wantErr) {
				t.Fatalf("want %v containing %q, got %v", tt.wantCode, tt.wantErr, err)
			}
		})
	}
}

func TestZonesPaged(t *testing.T) {
	m, p := open(t, mockToken, nil)
	zones, err := p.Zones(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != 5 || zones[4].Name != "other.dev" || zones[0].Status != "active" {
		t.Fatalf("zones = %+v", zones)
	}
	if n := len(m.requests); n != 3 {
		t.Errorf("%d requests, want 3 pages: %v", n, m.requests)
	}
}

func TestRecords(t *testing.T) {
	_, p := open(t, mockToken, nil)
	recs, err := p.Records(context.Background(), dns.Zone{ID: "z1", Name: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("records = %+v", recs)
	}
	if recs[0].Proxied == nil || !*recs[0].Proxied || recs[0].Zone != "example.com" {
		t.Errorf("A record = %+v, want proxied", recs[0])
	}
	if recs[1].Type != "MX" || recs[1].Proxied != nil {
		t.Errorf("MX record = %+v, want no proxied flag", recs[1])
	}
	if recs[2].Comment != "kept" {
		t.Errorf("comment = %q", recs[2].Comment)
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	m, p := open(t, mockToken, nil)
	ctx := context.Background()
	zone := dns.Zone{ID: "z1", Name: "example.com"}
	yes := true

	created, err := p.Create(ctx, zone, dns.Record{Type: "A", Name: "new.example.com", Content: "9.9.9.9", TTL: 1, Proxied: &yes})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Proxied == nil || !*created.Proxied {
		t.Fatalf("created = %+v", created)
	}
	if got := m.bodies[0]; got["type"] != "A" || got["content"] != "9.9.9.9" || got["proxied"] != true {
		t.Errorf("create body = %v", got)
	}

	// A TXT record must not send the proxied flag.
	if _, err := p.Create(ctx, zone, dns.Record{Type: "TXT", Name: "t.example.com", Content: "v=x", TTL: 120, Proxied: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, has := m.bodies[1]["proxied"]; has {
		t.Errorf("TXT body has proxied: %v", m.bodies[1])
	}

	created.Content = "8.8.8.8"
	no := false
	created.Proxied = &no
	updated, err := p.Update(ctx, zone, *created)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Content != "8.8.8.8" || *updated.Proxied {
		t.Errorf("updated = %+v", updated)
	}
	if got := m.requests[len(m.requests)-1]; got != "PUT /zones/z1/dns_records/"+created.ID {
		t.Errorf("last request = %s", got)
	}

	if err := p.Delete(ctx, zone, created.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(ctx, zone, created.ID); err == nil || !strings.Contains(err.Error(), "Record does not exist") {
		t.Errorf("deleting twice: %v", err)
	}
}

func TestErrorsCarryCloudflareMessages(t *testing.T) {
	_, p := open(t, mockToken, nil)
	ctx := context.Background()

	_, err := p.Create(ctx, dns.Zone{ID: "z1"}, dns.Record{Type: "A", Name: "x.example.com", Content: "bad", TTL: 1})
	ae := apperr.As(err)
	if ae == nil || ae.Code != apperr.General || !strings.Contains(ae.Message, "Content for A record is invalid") || !strings.Contains(ae.Message, "9005") {
		t.Errorf("create error = %v", err)
	}

	_, err = p.Records(ctx, dns.Zone{ID: "nope"})
	if err == nil || !strings.Contains(err.Error(), "Could not route") {
		t.Errorf("unknown zone error = %v", err)
	}

	if _, err := p.Update(ctx, dns.Zone{ID: "z1"}, dns.Record{Type: "A"}); err == nil {
		t.Error("update without an ID must fail")
	}
}

func TestNonJSONFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	p, err := New(config.ProviderOptions{"api_url": srv.URL}, config.ProviderOptions{"api_token": mockToken})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Zones(context.Background()); err == nil || !strings.Contains(err.Error(), "502") {
		t.Errorf("error = %v, want the HTTP status", err)
	}
}

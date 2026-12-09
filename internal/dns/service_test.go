package dns

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
)

// fakeProvider is an in-memory Provider for the service tests.
type fakeProvider struct {
	mu      sync.Mutex
	caps    Capabilities
	zones   []Zone
	records []Record
	nextID  int
}

func (f *fakeProvider) Name() string                           { return "fake" }
func (f *fakeProvider) Capabilities() Capabilities             { return f.caps }
func (f *fakeProvider) Verify(context.Context) (string, error) { return "ok", nil }
func (f *fakeProvider) Zones(context.Context) ([]Zone, error)  { return f.zones, nil }

func (f *fakeProvider) Records(_ context.Context, z Zone) ([]Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Record
	for _, r := range f.records {
		if r.Zone == z.Name {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeProvider) Create(_ context.Context, z Zone, r Record) (*Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	r.ID, r.Zone = fmt.Sprintf("id%d", f.nextID), z.Name
	f.records = append(f.records, r)
	return &r, nil
}

func (f *fakeProvider) Update(_ context.Context, z Zone, r Record) (*Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.records {
		if f.records[i].ID == r.ID {
			r.Zone = z.Name
			f.records[i] = r
			return &r, nil
		}
	}
	return nil, fmt.Errorf("no record %s", r.ID)
}

func (f *fakeProvider) Delete(_ context.Context, _ Zone, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.records {
		if f.records[i].ID == id {
			f.records = append(f.records[:i], f.records[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("no record %s", id)
}

var (
	fakeOnce sync.Once
	current  *fakeProvider
	currentM sync.Mutex
)

// newTestService registers the fake provider (once) and returns a Service wired to a fresh instance of it.
func newTestService(t *testing.T, caps Capabilities) (*Service, *fakeProvider) {
	t.Helper()
	fakeOnce.Do(func() {
		Register(ProviderInfo{Name: "fake"}, func(options, secrets config.ProviderOptions) (Provider, error) {
			currentM.Lock()
			defer currentM.Unlock()
			return current, nil
		})
	})
	f := &fakeProvider{
		caps:  caps,
		zones: []Zone{{ID: "1", Name: "example.com"}, {ID: "2", Name: "sub.example.com"}, {ID: "3", Name: "example.org"}},
	}
	currentM.Lock()
	current = f
	currentM.Unlock()
	cfg := &config.Config{}
	cfg.DNS = config.DNSConfig{Provider: "fake", TTL: 1, TargetIP: "203.0.113.7"}
	return NewService(cfg, &config.Credentials{}), f
}

var fullCaps = Capabilities{Proxied: true, Types: []string{TypeA, TypeAAAA, TypeCNAME, TypeTXT}, MinTTL: 60, AutoTTL: true}
var plainCaps = Capabilities{Types: []string{TypeA, TypeAAAA, TypeCNAME}, MinTTL: 300}

func TestZoneForLongestMatch(t *testing.T) {
	s, _ := newTestService(t, fullCaps)
	tests := map[string]string{
		"example.com":        "example.com",
		"www.example.com.":   "example.com",
		"a.sub.example.com":  "sub.example.com",
		"SUB.example.com":    "sub.example.com",
		"deep.a.example.org": "example.org",
	}
	for name, want := range tests {
		z, err := s.ZoneFor(context.Background(), name)
		if err != nil || z.Name != want {
			t.Errorf("ZoneFor(%q) = %v, %v; want %s", name, z, err, want)
		}
	}
	for _, name := range []string{"notexample.com", "example.net"} {
		_, err := s.ZoneFor(context.Background(), name)
		if ae := apperr.As(err); ae == nil || ae.Code != apperr.BadArgs {
			t.Errorf("ZoneFor(%q) error = %v, want BadArgs", name, err)
		}
	}
}

func TestUpsertCreateUpdateUnchanged(t *testing.T) {
	s, f := newTestService(t, fullCaps)
	ctx := context.Background()
	yes := true

	res, err := s.Upsert(ctx, CreateRequest{Name: "App.Example.com", Proxied: &yes})
	if err != nil || res.Action != "created" {
		t.Fatalf("create = %+v, %v", res, err)
	}
	r := res.Record
	if r.Type != TypeA || r.Content != "203.0.113.7" || r.TTL != 1 || r.Proxied == nil || !*r.Proxied || r.Name != "app.example.com" || r.Zone != "example.com" {
		t.Errorf("created record = %+v", r)
	}

	res, err = s.Upsert(ctx, CreateRequest{Name: "app.example.com", Proxied: &yes})
	if err != nil || res.Action != "unchanged" {
		t.Fatalf("second upsert = %+v, %v", res, err)
	}

	res, err = s.Upsert(ctx, CreateRequest{Name: "app.example.com", Content: "198.51.100.1", Proxied: &yes})
	if err != nil || res.Action != "updated" || res.Record.Content != "198.51.100.1" || res.Record.ID != r.ID {
		t.Fatalf("update = %+v, %v", res, err)
	}
	if len(f.records) != 1 {
		t.Errorf("%d records, want 1", len(f.records))
	}

	// IPv6 content picks AAAA; an A and an AAAA record with one name coexist.
	res, err = s.Upsert(ctx, CreateRequest{Name: "app.example.com", Content: "2001:db8::1"})
	if err != nil || res.Action != "created" || res.Record.Type != TypeAAAA {
		t.Fatalf("aaaa = %+v, %v", res, err)
	}
	if len(f.records) != 2 {
		t.Errorf("%d records, want 2", len(f.records))
	}
}

func TestUpsertValidation(t *testing.T) {
	yes := true
	tests := []struct {
		name string
		caps Capabilities
		req  CreateRequest
		want string
	}{
		{"proxied unsupported", plainCaps, CreateRequest{Name: "a.example.com", Proxied: &yes}, "proxied"},
		{"type unsupported", plainCaps, CreateRequest{Name: "a.example.com", Type: "TXT", Content: "x"}, "can't manage TXT"},
		{"bad ipv4", fullCaps, CreateRequest{Name: "a.example.com", Content: "nope", Type: "A"}, "not an IPv4"},
		{"cname without content", fullCaps, CreateRequest{Name: "a.example.com", Type: "CNAME"}, "needs content"},
		{"ttl too low", plainCaps, CreateRequest{Name: "a.example.com", TTL: 30}, "at least 300"},
		{"no zone", fullCaps, CreateRequest{Name: "a.example.net"}, "No DNS zone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newTestService(t, tt.caps)
			_, err := s.Upsert(context.Background(), tt.req)
			ae := apperr.As(err)
			if ae == nil || ae.Code != apperr.BadArgs || !strings.Contains(ae.Message, tt.want) {
				t.Fatalf("error = %v, want BadArgs containing %q", err, tt.want)
			}
		})
	}
}

func TestUpsertProxiedDefaultsAndUnsupportedFalse(t *testing.T) {
	s, _ := newTestService(t, plainCaps)
	no := false
	res, err := s.Upsert(context.Background(), CreateRequest{Name: "a.example.com", Proxied: &no, TTL: 600})
	if err != nil || res.Record.Proxied != nil || res.Record.TTL != 600 {
		t.Fatalf("got %+v, %v; an explicit false on a non-proxy provider is ignored", res, err)
	}
	// The automatic TTL becomes the provider's minimum when it has none.
	res, err = s.Upsert(context.Background(), CreateRequest{Name: "b.example.com"})
	if err != nil || res.Record.TTL != 300 {
		t.Fatalf("got %+v, %v; want TTL 300", res, err)
	}
}

func TestDelete(t *testing.T) {
	s, f := newTestService(t, fullCaps)
	ctx := context.Background()
	for _, req := range []CreateRequest{
		{Name: "a.example.com"},
		{Name: "a.example.com", Content: "2001:db8::1"},
		{Name: "a.example.com", Type: TypeTXT, Content: "v=spf1"},
	} {
		if _, err := s.Upsert(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Delete(ctx, "a.example.com", "")
	if err != nil || len(got) != 2 || got[0].Action != "deleted" {
		t.Fatalf("delete = %+v, %v", got, err)
	}
	if len(f.records) != 1 || f.records[0].Type != TypeTXT {
		t.Errorf("left = %+v, want only the TXT record", f.records)
	}
	if _, err := s.Delete(ctx, "a.example.com", ""); apperr.As(err) == nil || apperr.As(err).Code != apperr.BadArgs {
		t.Errorf("deleting nothing: %v, want BadArgs", err)
	}
	if got, err := s.Delete(ctx, "a.example.com", "txt"); err != nil || len(got) != 1 {
		t.Errorf("delete txt = %+v, %v", got, err)
	}
}

func TestNotConfigured(t *testing.T) {
	s := NewService(&config.Config{}, &config.Credentials{})
	if s.Enabled() {
		t.Error("Enabled with no provider")
	}
	if _, err := s.Zones(context.Background()); apperr.As(err) == nil || apperr.As(err).Code != apperr.BadArgs {
		t.Errorf("error = %v, want BadArgs", err)
	}
	if c := s.Capabilities(); c.Proxied || len(c.Types) != 0 {
		t.Errorf("capabilities = %+v, want zero", c)
	}
}

func TestUpsertSeveralRecordsNeedsReplace(t *testing.T) {
	s, f := newTestService(t, fullCaps)
	ctx := context.Background()
	f.records = []Record{
		{ID: "a", Zone: "example.com", Type: TypeA, Name: "app.example.com", Content: "1.1.1.1", TTL: 1},
		{ID: "b", Zone: "example.com", Type: TypeA, Name: "app.example.com", Content: "2.2.2.2", TTL: 1},
	}
	_, err := s.Upsert(ctx, CreateRequest{Name: "app.example.com", Content: "9.9.9.9"})
	if ae := apperr.As(err); ae == nil || ae.Code != apperr.BadArgs || !strings.Contains(ae.Message, "1.1.1.1") || !strings.Contains(ae.Message, "2.2.2.2") {
		t.Fatalf("error = %v, want BadArgs listing both records", err)
	}
	if len(f.records) != 2 || f.records[0].Content != "1.1.1.1" {
		t.Errorf("records changed despite the refusal: %+v", f.records)
	}
	res, err := s.Upsert(ctx, CreateRequest{Name: "app.example.com", Content: "9.9.9.9", Replace: true})
	if err != nil || res.Action != "updated" {
		t.Fatalf("replace = %+v, %v", res, err)
	}
	if len(f.records) != 1 || f.records[0].Content != "9.9.9.9" {
		t.Errorf("records = %+v, want one record with the new content", f.records)
	}
}

func TestConflicts(t *testing.T) {
	s, f := newTestService(t, fullCaps)
	ctx := context.Background()
	f.records = []Record{
		{ID: "a", Zone: "example.com", Type: TypeA, Name: "prod.example.com", Content: "1.1.1.1", TTL: 1},
		{ID: "b", Zone: "example.com", Type: TypeA, Name: "same.example.com", Content: "203.0.113.7", TTL: 1},
		{ID: "c", Zone: "example.com", Type: TypeAAAA, Name: "v6.example.com", Content: "2001:db8::1", TTL: 1},
	}
	tests := []struct {
		name string
		want int
	}{{"prod.example.com", 1}, {"same.example.com", 0}, {"new.example.com", 0}, {"v6.example.com", 0}}
	for _, tt := range tests {
		got, err := s.Conflicts(ctx, CreateRequest{Name: tt.name})
		if err != nil || len(got) != tt.want {
			t.Errorf("Conflicts(%s) = %+v, %v; want %d", tt.name, got, err, tt.want)
		}
	}
}

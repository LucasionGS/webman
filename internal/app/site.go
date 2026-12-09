package app

import (
	"context"

	"github.com/LucasionGS/webman/internal/certs"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/webserver"
)

// RemoveSiteRequest is `webman site remove`.
type RemoveSiteRequest struct {
	Site     string `json:"site"`
	KeepLogs bool   `json:"keep_logs"`
	// Optional extras, default no (asked separately in the CLI/TUI).
	RemoveRoot bool `json:"remove_root"`
	RemoveCert bool `json:"remove_cert"`
}

// RemoveSiteResult reports RemoveSite.
type RemoveSiteResult struct {
	Change      *priv.Result `json:"change"`
	RootRemoved bool         `json:"root_removed"`
	CertRemoved bool         `json:"cert_removed"`
	Warnings    []string     `json:"warnings"`
}

// RemoveSite removes the vhost and optionally its web root and certificate.
func (a *App) RemoveSite(ctx context.Context, req RemoveSiteRequest, sink progress.Sink) (*RemoveSiteResult, error) {
	// TODO(builder)
	panic("not implemented")
}

// SiteSummary is a site row with its cert, for `site list --certs` and the TUI Sites table.
type SiteSummary struct {
	webserver.Site
	Cert *certs.SiteCert `json:"cert,omitempty"`
}

// ListSites returns sites, joined with cert state when withCerts is true.
func (a *App) ListSites(ctx context.Context, withCerts bool) ([]SiteSummary, error) {
	// TODO(builder)
	panic("not implemented")
}

// Dashboard is the TUI dashboard / `webman status` data.
type Dashboard struct {
	Server        *webserver.Status `json:"server"`
	Sites         int               `json:"sites"`
	EnabledSites  int               `json:"enabled_sites"`
	CertsExpiring []certs.Cert      `json:"certs_expiring"`
	Errors        []string          `json:"errors"` // parts that failed to load
}

// Dashboard collects the dashboard data; partial failures go to Errors.
func (a *App) Dashboard(ctx context.Context) (*Dashboard, error) {
	// TODO(builder)
	panic("not implemented")
}

package app

import (
	"context"

	"github.com/LucasionGS/webman/internal/certs"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/dns"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/templates"
	"github.com/LucasionGS/webman/internal/webserver"
)

// CreateSiteRequest is `webman site create` / `site.create`.
type CreateSiteRequest struct {
	Domain   string            `json:"domain"`
	Aliases  []string          `json:"aliases,omitempty"`
	Template string            `json:"template,omitempty"` // ref; "" = config.Templates.Default
	Vars     map[string]string `json:"vars,omitempty"`     // --var k=v
	Init     bool              `json:"init"`               // create root, copy files/, run init steps, provision DB
	Cert     bool              `json:"cert"`               // issue a certificate after creating
	DNS      bool              `json:"dns"`                // upsert an A record first
	Enable   bool              `json:"enable"`
	Proxied  *bool             `json:"proxied,omitempty"` // DNS proxied flag; nil = config default
}

// CreateSiteResult reports every step of CreateSite.
type CreateSiteResult struct {
	Site     *webserver.Site   `json:"site"`
	Template string            `json:"template"` // resolved ref
	Vars     map[string]string `json:"vars"`
	Change   *priv.Result      `json:"change"`
	DNS      *dns.ChangeResult `json:"dns,omitempty"`
	Database *db.Provisioned   `json:"database,omitempty"` // includes the generated password, shown once
	Cert     *certs.Cert       `json:"cert,omitempty"`
	Warnings []string          `json:"warnings"` // non-fatal step failures (e.g. cert failed after the site was created)
}

// CreateSite orchestrates site creation:
// resolve template → check availability → resolve vars (prompt may be nil) →
// [DNS upsert] → render vhost → Web.CreateSite (with log dir mkdir) →
// [--init: Scaffold, Provision DB + WriteDatabaseEnv, RunInit] → [Certs.Issue].
// Steps after the vhost is created report failures in Warnings instead of failing.
func (a *App) CreateSite(ctx context.Context, req CreateSiteRequest, prompt templates.PromptFunc, sink progress.Sink) (*CreateSiteResult, error) {
	// TODO(builder)
	panic("not implemented")
}

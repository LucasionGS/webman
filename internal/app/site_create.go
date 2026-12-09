package app

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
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
// [--init: Scaffold, Provision DB, RunInit, WriteDatabaseEnv] → [Certs.Issue].
// Steps after the vhost is created report failures in Warnings instead of failing,
// except --init: a failing scaffold or init step returns the error together with
// the partial result (the vhost stays in place), so callers can show what exists.
//
// The database env file is written after the init steps, because projects like
// Laravel create their own .env during init and the keys are upserted into it.
func (a *App) CreateSite(ctx context.Context, req CreateSiteRequest, prompt templates.PromptFunc, sink progress.Sink) (*CreateSiteResult, error) {
	sink = progress.Or(sink)
	ref := req.Template
	if ref == "" {
		ref = a.Config.Templates.Default
	}
	if ref == "" {
		ref = "static"
	}
	t, err := a.Templates.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if err := a.checkTemplateDeps(t, req.Init); err != nil {
		return nil, err
	}
	if _, err := a.Web.Site(ctx, req.Domain); err == nil {
		return nil, apperr.BadArg("Site already exists: %s.", req.Domain).WithHint("Edit it with `webman site edit %s`.", req.Domain)
	}

	rc, err := a.Templates.NewContext(ctx, req.Domain, req.Aliases)
	if err != nil {
		return nil, err
	}
	vars, err := a.Templates.ResolveVars(t, rc, req.Vars, prompt)
	if err != nil {
		return nil, err
	}
	content, err := a.Templates.RenderVhost(t, rc)
	if err != nil {
		return nil, err
	}
	if req.Cert {
		req.Enable = true // certbot's nginx plugin only sees enabled sites
	}
	res := &CreateSiteResult{Template: t.Ref, Vars: vars, Warnings: []string{}}

	if req.DNS {
		if err := a.createSiteDNS(ctx, req, rc, res, sink); err != nil {
			return nil, err
		}
	}

	sink.Step(fmt.Sprintf("Creating site %s from template %s...", req.Domain, t.Ref))
	var extra []priv.Op
	for _, dir := range uniqueDirs(rc.AccessLog, rc.ErrorLog) {
		extra = append(extra, priv.Op{Kind: priv.OpMkdir, Path: dir})
	}
	res.Site, res.Change, err = a.Web.CreateSite(ctx, webserver.CreateRequest{Name: req.Domain, Content: content, Enable: req.Enable, Extra: extra})
	if err != nil {
		return nil, err
	}

	if req.Init {
		if err := a.initSite(ctx, t, rc, res, sink); err != nil {
			return res, err
		}
	}

	if req.Cert {
		a.createSiteCert(ctx, req, res, sink)
	}
	return res, nil
}

// checkTemplateDeps returns apperr.MissingDep when the template cannot be used here.
func (a *App) checkTemplateDeps(t *templates.Template, init bool) error {
	av := a.Templates.Availability(t)
	missing, hint := "", ""
	switch {
	case av.Status == templates.Unavailable:
		missing = av.MissingVhost[0]
	case av.Status == templates.VhostOnly && init:
		missing = av.MissingInit[0]
	default:
		return nil
	}
	hint = a.OS.InstallHint(missing)
	err := apperr.Missing(missing, hint)
	if av.Status == templates.Unavailable {
		err.Message = fmt.Sprintf("Template %s needs %s, which is not installed.", t.Ref, missing)
	} else {
		err.Message = fmt.Sprintf("Template %s needs %s for --init, which is not installed.", t.Ref, missing)
		err.Hint += "\nWithout --init the template still creates the vhost."
	}
	return err
}

// uniqueDirs returns the distinct parent directories of paths.
func uniqueDirs(paths ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		if dir := filepath.Dir(p); !seen[dir] {
			seen[dir] = true
			out = append(out, dir)
		}
	}
	return out
}

// notImplemented runs fn and reports whether the service behind it is still a
// skeleton stub (it panics with "not implemented"). Any other panic is re-raised.
func notImplemented(fn func()) (stub bool) {
	defer func() {
		if r := recover(); r != nil {
			if msg, ok := r.(string); ok && msg == "not implemented" {
				stub = true
				return
			}
			panic(r)
		}
	}()
	fn()
	return false
}

// createSiteDNS upserts the A records before the vhost exists. A failing
// provider stops creation; a provider that is not available yet only warns.
func (a *App) createSiteDNS(ctx context.Context, req CreateSiteRequest, rc *templates.RenderContext, res *CreateSiteResult, sink progress.Sink) error {
	if !a.DNS.Enabled() {
		return apperr.BadArg("No DNS provider is configured.").WithHint("Set one with `webman config set dns.provider cloudflare`, or leave out --dns.")
	}
	names := append([]string{req.Domain}, rc.Aliases...)
	for _, name := range names {
		sink.Step(fmt.Sprintf("Creating DNS record for %s...", name))
		var change *dns.ChangeResult
		var err error
		if notImplemented(func() { change, err = a.DNS.Upsert(ctx, dns.CreateRequest{Name: name, Proxied: req.Proxied}) }) {
			res.Warnings = append(res.Warnings, "DNS records are not available yet, so --dns was skipped.")
			return nil
		}
		if err != nil {
			return err
		}
		if name == req.Domain {
			res.DNS = change
		}
	}
	return nil
}

// createSiteCert issues the certificate; any failure is a warning because the site already exists.
func (a *App) createSiteCert(ctx context.Context, req CreateSiteRequest, res *CreateSiteResult, sink progress.Sink) {
	sink.Step(fmt.Sprintf("Issuing a certificate for %s...", req.Domain))
	var cert *certs.Cert
	var err error
	if notImplemented(func() { cert, err = a.Certs.Issue(ctx, certs.IssueRequest{Site: req.Domain}, sink) }) {
		res.Warnings = append(res.Warnings, "Certificates are not available yet, so --cert was skipped.")
		return
	}
	if err != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("The site was created, but the certificate failed: %s Retry with `webman cert issue %s`.", apperr.From(err).Message, req.Domain))
		return
	}
	res.Cert = cert
}

// initSite creates the web root, provisions the database and runs the init steps.
func (a *App) initSite(ctx context.Context, t *templates.Template, rc *templates.RenderContext, res *CreateSiteResult, sink progress.Sink) error {
	if err := a.Templates.Scaffold(ctx, t, rc, sink); err != nil {
		return a.initFailed(err, rc.Domain)
	}
	provisioned := false
	if t.Database != nil && t.Database.Create {
		sink.Step("Creating the project database...")
		var p *db.Provisioned
		var err error
		if notImplemented(func() { p, err = a.DB.Provision(ctx, db.ProvisionRequest{Name: dbName(rc.Domain)}) }) {
			res.Warnings = append(res.Warnings, "Database provisioning is not available yet, so no database was created. Create one by hand and put its credentials in the project's config.")
		} else if err != nil {
			return a.initFailed(err, rc.Domain)
		} else {
			res.Database = p
			rc.DB = &templates.DBInfo{Engine: p.Engine, Name: p.Name, User: p.User, Password: p.Password, Host: p.Server, Port: p.Port, Socket: p.Socket}
			provisioned = true
		}
	}
	if err := a.Templates.RunInit(ctx, t, rc, sink); err != nil {
		return a.initFailed(err, rc.Domain)
	}
	if provisioned {
		if err := a.Templates.WriteDatabaseEnv(t, rc); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("The database was created, but %s could not be updated: %s", t.Database.EnvFile, apperr.From(err).Message))
		}
	}
	return nil
}

// initFailed adds what to do next to an error that happened after the vhost was created.
func (a *App) initFailed(err error, domain string) error {
	ae := apperr.From(err)
	if ae.Code == apperr.NeedsSudo || ae.Code == apperr.MissingDep {
		return err
	}
	cp := *ae
	if cp.Hint == "" {
		cp.Hint = fmt.Sprintf("The site %s was created. Remove it with `webman site remove %s`.", domain, domain)
	}
	return &cp
}

var nonIdent = regexp.MustCompile(`[^a-z0-9]+`)

// dbName derives a database name from a domain: "my-site.example.com" → "my_site_example_com".
func dbName(domain string) string {
	name := strings.Trim(nonIdent.ReplaceAllString(strings.ToLower(domain), "_"), "_")
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		name = "db_" + name
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

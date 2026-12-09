package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/certs"
)

// registerCert registers the cert area. Methods: cert.list, cert.status, cert.issue, cert.install, cert.renew, cert.delete, cert.timer.
func registerCert(r *Registry, a *app.App) {
	Register(r, "cert.list", "List certbot certificates (and certificates vhosts use outside certbot) with expiry and the sites using them.", Options{}, func(ctx context.Context, p None) ([]certs.Cert, error) {
		return a.Certs.List(ctx)
	})
	Register(r, "cert.status", "Show the certificate state of every site (or one), the renewal timer and whether certbot is installed.", Options{}, func(ctx context.Context, p CertSiteParams) (*certs.Status, error) {
		return a.Certs.Status(ctx, p.Site)
	})
	Register(r, "cert.issue", "Issue a certificate for a site with certbot. Returns null for a dry run.", Options{Mutating: true}, func(ctx context.Context, p certs.IssueRequest) (*certs.Cert, error) {
		return a.Certs.Issue(ctx, p, nil)
	})
	Register(r, "cert.install", "Install a certbot certificate into a site's vhost (TLS listeners, certificate lines, http to https redirect).", Options{Mutating: true}, func(ctx context.Context, p certs.InstallRequest) (*certs.InstallResult, error) {
		return a.Certs.Install(ctx, p, nil)
	})
	Register(r, "cert.renew", "Renew one certificate (name) or all of them, optionally as a dry run.", Options{Mutating: true}, func(ctx context.Context, p CertRenewParams) (*CertAction, error) {
		if err := a.Certs.RenewWith(ctx, certs.RenewRequest{Name: p.Name, DryRun: p.DryRun, Server: p.Server}, nil); err != nil {
			return nil, err
		}
		return &CertAction{Name: p.Name, Action: "renewed", DryRun: p.DryRun}, nil
	})
	Register(r, "cert.delete", "Delete a certbot certificate by name. Refused while an enabled site uses it.", Options{Mutating: true}, func(ctx context.Context, p CertNameParams) (*CertAction, error) {
		if err := a.Certs.Delete(ctx, p.Name, nil); err != nil {
			return nil, err
		}
		return &CertAction{Name: p.Name, Action: "deleted"}, nil
	})
	Register(r, "cert.timer", "Report the automatic renewal timer.", Options{}, func(ctx context.Context, p None) (*certs.RenewTimer, error) {
		return a.Certs.Timer(ctx)
	})
}

// CertSiteParams selects a site; "" means all sites.
type CertSiteParams struct {
	Site string `json:"site,omitempty"`
}

// CertRenewParams are the params of cert.renew.
type CertRenewParams struct {
	Name   string `json:"name,omitempty"` // lineage name; "" = all
	DryRun bool   `json:"dry_run,omitempty"`
	Server string `json:"server,omitempty"` // ACME directory URL, for test CAs
}

// CertNameParams names a certbot lineage.
type CertNameParams struct {
	Name string `json:"name"`
}

// CertAction is the result of cert.renew and cert.delete.
type CertAction struct {
	Name   string `json:"name"`
	Action string `json:"action"`
	DryRun bool   `json:"dry_run,omitempty"`
}

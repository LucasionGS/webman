package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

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
	// NoSnapshot skips saving the web root's contents to history before it is deleted
	// (faster for big roots, but the removal can't be rolled back). Only used with RemoveRoot.
	NoSnapshot bool `json:"no_snapshot,omitempty"`
}

// RemoveSiteResult reports RemoveSite.
type RemoveSiteResult struct {
	Change      *priv.Result `json:"change"`
	RootRemoved bool         `json:"root_removed"`
	CertRemoved bool         `json:"cert_removed"`
	Warnings    []string     `json:"warnings"`
}

// RemoveSite removes the vhost and optionally its web root and certificate.
// Failures after the vhost is gone (root or cert) are reported as warnings.
func (a *App) RemoveSite(ctx context.Context, req RemoveSiteRequest, sink progress.Sink) (*RemoveSiteResult, error) {
	sink = progress.Or(sink)
	site, err := a.Web.Site(ctx, req.Site)
	if err != nil {
		return nil, err
	}
	res := &RemoveSiteResult{Warnings: []string{}}

	// Look the certificate up while the vhost still exists (the mapping uses its ssl_certificate path).
	var cert *certs.Cert
	if req.RemoveCert {
		sc, err := a.Certs.Sites(ctx, site.Name)
		switch {
		case err != nil:
			res.Warnings = append(res.Warnings, "Could not look up the certificate: "+err.Error())
		case len(sc) == 0 || sc[0].Cert == nil:
			res.Warnings = append(res.Warnings, "No certbot certificate belongs to this site.")
		default:
			cert = sc[0].Cert
		}
	}

	sink.Step(fmt.Sprintf("Removing site %s...", site.Name))
	res.Change, err = a.Web.RemoveSite(ctx, site.Name, webserver.RemoveOptions{KeepLogs: req.KeepLogs})
	if err != nil {
		return nil, err
	}

	if req.RemoveRoot {
		root, why := a.removableRoot(site)
		if root == "" {
			res.Warnings = append(res.Warnings, why)
		} else {
			sink.Step(fmt.Sprintf("Removing web root %s...", root))
			tx := priv.NewTransaction("site.remove-root", "Remove web root of "+site.Name).Remove(root, true)
			tx.NoSnapshot = req.NoSnapshot
			if _, err := a.Priv.Apply(ctx, tx); err != nil {
				res.Warnings = append(res.Warnings, "Could not remove the web root: "+err.Error())
			} else {
				res.RootRemoved = true
			}
		}
	}

	if cert != nil {
		if others := otherSites(cert.Sites, site.Name); len(others) > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Certificate %s is still used by %s, so it was kept.", cert.Name, strings.Join(others, ", ")))
		} else {
			sink.Step(fmt.Sprintf("Deleting certificate %s...", cert.Name))
			if err := a.Certs.Delete(ctx, cert.Name, sink); err != nil {
				res.Warnings = append(res.Warnings, "Could not delete the certificate: "+err.Error())
			} else {
				res.CertRemoved = true
			}
		}
	}
	return res, nil
}

// removableRoot returns the directory `--remove-root` may delete: the
// configured web root of the site, and only when the site's root lies inside
// it. Otherwise it returns "" and the reason.
func (a *App) removableRoot(site *webserver.Site) (root, reason string) {
	candidate := filepath.Clean(a.Config.SiteRoot(site.Name))
	switch {
	case site.Root == "":
		return "", "The site has no root directory, so nothing was removed."
	case !filepath.IsAbs(candidate) || strings.Count(candidate, "/") < 3:
		return "", fmt.Sprintf("Refusing to remove %s: it is too close to the filesystem root.", candidate)
	case site.Root != candidate && !strings.HasPrefix(site.Root, candidate+"/"):
		return "", fmt.Sprintf("The site root %s is outside the configured web root (%s), so it was kept.", site.Root, candidate)
	}
	return candidate, ""
}

func otherSites(sites []string, name string) []string {
	var out []string
	for _, s := range sites {
		if s != name {
			out = append(out, s)
		}
	}
	return out
}

// SiteSummary is a site row with its cert, for `site list --certs` and the TUI Sites table.
type SiteSummary struct {
	webserver.Site
	Cert *certs.SiteCert `json:"cert,omitempty"`
}

// ListSites returns sites, joined with cert state when withCerts is true.
// Cert lookup failures leave the Cert fields empty instead of failing the list.
func (a *App) ListSites(ctx context.Context, withCerts bool) ([]SiteSummary, error) {
	sites, err := a.Web.Sites(ctx)
	if err != nil {
		return nil, err
	}
	var byName map[string]certs.SiteCert
	if withCerts {
		if all, err := a.Certs.Sites(ctx, ""); err == nil {
			byName = make(map[string]certs.SiteCert, len(all))
			for _, sc := range all {
				byName[sc.Site] = sc
			}
		}
	}
	out := make([]SiteSummary, len(sites))
	for i, s := range sites {
		out[i] = SiteSummary{Site: s}
		if sc, ok := byName[s.Name]; ok {
			sc := sc
			out[i].Cert = &sc
		}
	}
	return out, nil
}

// SiteLogs are the log file paths of one site.
type SiteLogs struct {
	Access []string `json:"access"`
	Error  []string `json:"error"`
	// Inherited is true when the site sets no log of its own and the server-wide logs are listed.
	Inherited bool `json:"inherited"`
}

// SiteLogPaths returns a site's access and error log paths, or the server-wide
// ones when the site doesn't set its own.
func (a *App) SiteLogPaths(ctx context.Context, name string) (*SiteLogs, error) {
	site, err := a.Web.Site(ctx, name)
	if err != nil {
		return nil, err
	}
	access, errs := site.AccessLogs, site.ErrorLogs
	out := &SiteLogs{Access: []string{}, Error: []string{}}
	if len(access) == 0 || len(errs) == 0 {
		defAccess, defErrs, err := a.Web.DefaultLogs(ctx)
		if err != nil {
			return nil, err
		}
		if len(access) == 0 {
			access, out.Inherited = defAccess, true
		}
		if len(errs) == 0 {
			errs, out.Inherited = defErrs, true
		}
	}
	for _, l := range access {
		out.Access = append(out.Access, l.Path)
	}
	for _, l := range errs {
		out.Error = append(out.Error, l.Path)
	}
	return out, nil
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
	d := &Dashboard{CertsExpiring: []certs.Cert{}, Errors: []string{}}
	st, err := a.Web.Status(ctx)
	if err != nil {
		d.Errors = append(d.Errors, "status: "+err.Error())
	} else {
		d.Server, d.Sites, d.EnabledSites = st, st.SiteCount, st.EnabledSites
	}
	list, err := a.Certs.List(ctx)
	if err != nil {
		d.Errors = append(d.Errors, "certs: "+err.Error())
	}
	for _, c := range list {
		if c.Status != certs.StatusValid {
			d.CertsExpiring = append(d.CertsExpiring, c)
		}
	}
	return d, nil
}

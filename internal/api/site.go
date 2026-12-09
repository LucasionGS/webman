package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/webserver"
)

// registerSite registers the site area. Methods: site.list, site.show, site.read, site.write, site.logs, site.enable, site.disable, site.remove.
// site.create belongs to the templates area (api/template.go).
func registerSite(r *Registry, a *app.App) {
	Register(r, "site.list", "List sites.", Options{}, func(ctx context.Context, p SiteListParams) ([]app.SiteSummary, error) {
		return a.ListSites(ctx, p.Certs)
	})
	Register(r, "site.show", "Show one site's details.", Options{}, func(ctx context.Context, p SiteParams) (*webserver.Site, error) {
		return a.Web.Site(ctx, p.Site)
	})
	Register(r, "site.read", "Read a site's raw config file.", Options{}, func(ctx context.Context, p SiteParams) (*SiteContent, error) {
		data, err := a.Web.ReadSite(ctx, p.Site)
		if err != nil {
			return nil, err
		}
		return &SiteContent{Site: p.Site, Content: string(data)}, nil
	})
	Register(r, "site.write", "Replace a site's config file (validated, reloaded, rolled back on error).", Options{Mutating: true}, func(ctx context.Context, p SiteWriteParams) (*priv.Result, error) {
		return a.Web.WriteSite(ctx, p.Site, []byte(p.Content))
	})
	Register(r, "site.logs", "Show a site's access and error log paths.", Options{}, func(ctx context.Context, p SiteParams) (*app.SiteLogs, error) {
		return a.SiteLogPaths(ctx, p.Site)
	})
	Register(r, "site.enable", "Enable a site.", Options{Mutating: true}, func(ctx context.Context, p SiteParams) (*priv.Result, error) {
		return a.Web.EnableSite(ctx, p.Site)
	})
	Register(r, "site.disable", "Disable a site.", Options{Mutating: true}, func(ctx context.Context, p SiteParams) (*priv.Result, error) {
		return a.Web.DisableSite(ctx, p.Site)
	})
	Register(r, "site.remove", "Delete a site, optionally with its web root and certificate.", Options{Mutating: true}, func(ctx context.Context, p app.RemoveSiteRequest) (*app.RemoveSiteResult, error) {
		return a.RemoveSite(ctx, p, progress.Discard)
	})
}

// SiteParams addresses one site.
type SiteParams struct {
	Site string `json:"site"`
}

// SiteListParams are the params of site.list.
type SiteListParams struct {
	Certs bool `json:"certs"`
}

// SiteContent is the result of site.read.
type SiteContent struct {
	Site    string `json:"site"`
	Content string `json:"content"`
}

// SiteWriteParams are the params of site.write.
type SiteWriteParams struct {
	Site    string `json:"site"`
	Content string `json:"content"`
}

package api

import (
	"context"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/priv"
)

// registerSite registers the site area. Methods: site.list, site.show, site.read, site.write, site.create, site.enable, site.disable, site.remove.
func registerSite(r *Registry, a *app.App) {
	Register(r, "site.list", "List sites.", Options{}, func(ctx context.Context, p SiteListParams) ([]app.SiteSummary, error) {
		return a.ListSites(ctx, p.Certs)
	})
	Register(r, "site.enable", "Enable a site.", Options{Mutating: true}, func(ctx context.Context, p SiteParams) (*priv.Result, error) {
		return a.Web.EnableSite(ctx, p.Site)
	})
	// TODO(builder): remaining site.* methods.
}

// SiteParams addresses one site.
type SiteParams struct {
	Site string `json:"site"`
}

// SiteListParams are the params of site.list.
type SiteListParams struct {
	Certs bool `json:"certs"`
}

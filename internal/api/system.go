package api

import (
	"context"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
)

// registerSystem registers the system area. Methods: api.list, version, analyze, init, config.get, config.set, config.keys.
func registerSystem(r *Registry, a *app.App) {
	Register(r, "analyze", "Detect the nginx setup (read-only).", Options{}, func(ctx context.Context, p analyze.Options) (*analyze.Result, error) {
		return a.Analyzer.Run(ctx, p)
	})
	Register(r, "init", "Write config.yaml from an analysis.", Options{Mutating: true}, func(ctx context.Context, p app.InitRequest) (*app.InitResult, error) {
		return a.Init(ctx, p)
	})
	// TODO(builder): api.list (returns r.List()), version, config.get, config.set, config.keys.
}

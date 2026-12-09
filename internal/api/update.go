package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/update"
)

// registerUpdate registers the update area. Methods: update.check, update.install.
func registerUpdate(r *Registry, a *app.App) {
	Register(r, "update.check", "Compare the running version with the latest webman release.", Options{}, func(ctx context.Context, p None) (*update.CheckResult, error) {
		return a.Update.Check(ctx)
	})
	Register(r, "update.install", "Download, verify and install the latest (or a given) webman release over this binary.", Options{Mutating: true}, func(ctx context.Context, p update.InstallOptions) (*update.InstallResult, error) {
		return a.Update.Install(ctx, &p, progress.Discard)
	})
}

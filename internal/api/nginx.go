package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// registerNginx registers the nginx area. Methods: nginx.test, nginx.status, nginx.control, nginx.analyze, nginx.init.
func registerNginx(r *Registry, a *app.App) {
	Register(r, "nginx.test", "Run the config test (nginx -t). A failing config is ok=false, not an error.", Options{}, func(ctx context.Context, p None) (*webserver.TestResult, error) {
		return a.Web.Test(ctx)
	})
	Register(r, "nginx.status", "Report the web server's runtime state.", Options{}, func(ctx context.Context, p None) (*webserver.Status, error) {
		return a.Web.Status(ctx)
	})
	Register(r, "nginx.analyze", "Detect the nginx setup with evidence (read-only).", Options{}, func(ctx context.Context, p NginxAnalyzeParams) (*analyze.Result, error) {
		return a.Analyzer.Run(ctx, analyze.Options{UseSudo: p.UseSudo})
	})
	Register(r, "nginx.init", "Analyze, write config.yaml and apply accepted suggestions.", Options{Mutating: true}, func(ctx context.Context, p app.InitRequest) (*app.InitResult, error) {
		return a.Init(ctx, p)
	})
	Register(r, "nginx.control", "Reload, restart, start or stop the web server (reload and restart test the config first).", Options{Mutating: true}, func(ctx context.Context, p NginxControlParams) (*priv.CommandOutput, error) {
		return a.Web.Control(ctx, p.Action)
	})
}

// NginxAnalyzeParams are the params of nginx.analyze.
type NginxAnalyzeParams struct {
	UseSudo bool `json:"use_sudo"`
}

// NginxControlParams are the params of nginx.control.
type NginxControlParams struct {
	Action webserver.Action `json:"action"` // reload | restart | start | stop
}

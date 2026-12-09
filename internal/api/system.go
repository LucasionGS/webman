package api

import (
	"context"
	"runtime"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
)

// VersionInfo is the result of `version` (and of `webman version --json`).
type VersionInfo struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Go       string `json:"go"`
}

// ConfigKeyParams addresses one config key.
type ConfigKeyParams struct {
	Key string `json:"key"`
}

// ConfigSetParams are the params of config.set.
type ConfigSetParams struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// registerSystem registers the system area. Methods: api.list, version, analyze, init, config.get, config.set, config.keys.
func registerSystem(r *Registry, a *app.App) {
	Register(r, "api.list", "List the API methods with their params.", Options{}, func(ctx context.Context, p None) ([]MethodInfo, error) {
		return r.List(), nil
	})
	Register(r, "version", "Return the webman version and platform.", Options{}, func(ctx context.Context, p None) (*VersionInfo, error) {
		return &VersionInfo{Version: buildinfo.Version, Platform: buildinfo.Platform(), Go: runtime.Version()}, nil
	})
	Register(r, "analyze", "Detect the nginx setup (read-only).", Options{}, func(ctx context.Context, p analyze.Options) (*analyze.Result, error) {
		return a.Analyzer.Run(ctx, p)
	})
	Register(r, "init", "Write config.yaml from an analysis.", Options{Mutating: true}, func(ctx context.Context, p app.InitRequest) (*app.InitResult, error) {
		return a.Init(ctx, p)
	})
	Register(r, "config.keys", "List every setting with its type and current value.", Options{}, func(ctx context.Context, p None) ([]config.KeyInfo, error) {
		return a.Config.Keys(), nil
	})
	Register(r, "config.get", "Return one setting.", Options{}, func(ctx context.Context, p ConfigKeyParams) (config.KeyInfo, error) {
		if p.Key == "" {
			return config.KeyInfo{}, apperr.BadArg("Missing param: key.").WithHint("Use `config.keys` to list every setting.")
		}
		return a.Config.Lookup(p.Key)
	})
	Register(r, "config.set", "Change one setting and save config.yaml.", Options{Mutating: true}, func(ctx context.Context, p ConfigSetParams) (config.KeyInfo, error) {
		if p.Key == "" {
			return config.KeyInfo{}, apperr.BadArg("Missing param: key.")
		}
		if !a.IsConfigured() {
			return config.KeyInfo{}, apperr.Failed("webman is not configured yet.").WithHint("Run `webman init` first.")
		}
		if err := a.Config.Set(p.Key, p.Value); err != nil {
			return config.KeyInfo{}, err
		}
		if err := a.SaveConfig(); err != nil {
			return config.KeyInfo{}, err
		}
		return a.Config.Lookup(p.Key)
	})
}

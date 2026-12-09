package app

import (
	"context"

	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/LucasionGS/webman/internal/priv"
)

// InitRequest applies an analysis (possibly edited in the wizard) to the config.
type InitRequest struct {
	// Result is the analysis to apply; nil = run a fresh analysis.
	Result *analyze.Result `json:"result,omitempty"`
	// Overrides are dotted config keys set after applying Result, e.g. {"web.root": "/srv/www/{domain}"}.
	Overrides map[string]string `json:"overrides,omitempty"`
	// Accept lists suggestion IDs to apply, e.g. analyze.SuggestSitesLayout.
	Accept []string `json:"accept,omitempty"`
	// UseSudo allows the analysis to use `nginx -T` through sudo.
	UseSudo bool `json:"use_sudo"`
}

// InitResult reports what init did.
type InitResult struct {
	ConfigFile string          `json:"config_file"`
	Analysis   *analyze.Result `json:"analysis"`
	Applied    []string        `json:"applied"`           // suggestion IDs applied
	Changes    []*priv.Result  `json:"changes,omitempty"` // transactions run for suggestions
}

// Init runs (or takes) an analysis, writes config.yaml from it plus
// overrides, and applies accepted suggestions (e.g. nginx.SetupSitesLayout).
// Used by `webman init`, `init -y` and the first-run wizard in the TUI.
func (a *App) Init(ctx context.Context, req InitRequest) (*InitResult, error) {
	// TODO(builder): Analyzer.Run → Result.Apply(a.Config) → Config.Set(overrides) → SaveConfig → suggestions → rebuild a.Nginx layout.
	panic("not implemented")
}

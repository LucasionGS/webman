package app

import (
	"context"
	"sort"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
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
func (a *App) Init(ctx context.Context, req InitRequest) (result *InitResult, err error) {
	// A failed init leaves the in-memory config as it was.
	prev := *a.Config
	defer func() {
		if err != nil {
			*a.Config = prev
		}
	}()
	res := req.Result
	if res == nil {
		res, err = a.Analyzer.Run(ctx, analyze.Options{UseSudo: req.UseSudo})
		if err != nil {
			return nil, err
		}
	}
	for _, id := range req.Accept {
		if id != analyze.SuggestSitesLayout {
			return nil, apperr.BadArg("Unknown or unsupported suggestion: %s.", id).
				WithHint("Supported: %s.", analyze.SuggestSitesLayout)
		}
	}

	res.Apply(a.Config)
	keys := make([]string, 0, len(req.Overrides))
	for k := range req.Overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err = a.Config.Set(k, req.Overrides[k]); err != nil {
			return nil, err
		}
	}

	out := &InitResult{ConfigFile: a.Paths.ConfigFile, Analysis: res, Applied: []string{}}
	for _, id := range req.Accept {
		// The sites layout is created in the layout the config now describes.
		a.Config.Nginx.Layout = config.LayoutSites
		var change *priv.Result
		change, err = a.Nginx.SetupSitesLayout(ctx)
		if err != nil {
			return nil, err
		}
		out.Applied = append(out.Applied, id)
		out.Changes = append(out.Changes, change)
	}
	if err = a.SaveConfig(); err != nil {
		return nil, err
	}
	return out, nil
}

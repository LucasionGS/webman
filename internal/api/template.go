package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/templates"
)

// registerTemplate registers the template area. Methods: template.list, template.show, template.validate, template.new, template.source.list|add|remove|update.
// It also registers site.create, which belongs here because it is a template workflow.
func registerTemplate(r *Registry, a *app.App) {
	Register(r, "template.list", "List templates from all sources with their availability.", Options{}, func(ctx context.Context, p None) ([]templates.Listing, error) {
		return a.Templates.List(ctx)
	})
	Register(r, "template.show", "Show one template (NAME or source/name) with its availability.", Options{}, func(ctx context.Context, p TemplateParams) (*templates.Listing, error) {
		t, err := a.Templates.Get(ctx, p.Template)
		if err != nil {
			return nil, err
		}
		return &templates.Listing{Template: t, Availability: a.Templates.Availability(t)}, nil
	})
	Register(r, "template.validate", "Check a template directory.", Options{}, func(ctx context.Context, p TemplateValidateParams) ([]templates.Problem, error) {
		return a.Templates.Validate(ctx, p.Dir)
	})
	Register(r, "template.new", "Scaffold a local template, optionally copied from another one.", Options{Mutating: true}, func(ctx context.Context, p TemplateNewParams) (*TemplateNewResult, error) {
		dir, err := a.Templates.New(ctx, p.Name, p.From)
		if err != nil {
			return nil, err
		}
		return &TemplateNewResult{Name: p.Name, Path: dir}, nil
	})
	Register(r, "template.source.list", "List template sources.", Options{}, func(ctx context.Context, p None) ([]templates.SourceInfo, error) {
		return a.Templates.Sources(ctx)
	})
	Register(r, "template.source.add", "Add a git (url) or dir (path) template source.", Options{Mutating: true}, func(ctx context.Context, p config.TemplateSource) (*config.TemplateSource, error) {
		if p.Type == "" {
			p.Type = templates.KindGit
			if p.Path != "" {
				p.Type = templates.KindDir
			}
		}
		if err := a.Templates.AddSource(ctx, p, progress.Discard); err != nil {
			return nil, err
		}
		return &p, nil
	})
	Register(r, "template.source.remove", "Remove a template source and its clone.", Options{Mutating: true}, func(ctx context.Context, p SourceParams) (*None, error) {
		return &None{}, a.Templates.RemoveSource(ctx, p.Name)
	})
	Register(r, "template.source.update", "Pull git template sources (no names = all).", Options{Mutating: true}, func(ctx context.Context, p SourceUpdateParams) (*None, error) {
		return &None{}, a.Templates.UpdateSources(ctx, p.Names, progress.Discard)
	})
	Register(r, "site.create", "Create a site from a template (variables without a default must be passed in vars).", Options{Mutating: true}, func(ctx context.Context, p app.CreateSiteRequest) (*app.CreateSiteResult, error) {
		return a.CreateSite(ctx, p, nil, progress.Discard)
	})
}

// TemplateParams addresses one template.
type TemplateParams struct {
	Template string `json:"template"`
}

// TemplateValidateParams are the params of template.validate.
type TemplateValidateParams struct {
	Dir string `json:"dir"`
}

// TemplateNewParams are the params of template.new.
type TemplateNewParams struct {
	Name string `json:"name"`
	From string `json:"from,omitempty"`
}

// TemplateNewResult is the result of template.new.
type TemplateNewResult struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// SourceParams addresses one template source.
type SourceParams struct {
	Name string `json:"name"`
}

// SourceUpdateParams are the params of template.source.update.
type SourceUpdateParams struct {
	Names []string `json:"names,omitempty"`
}

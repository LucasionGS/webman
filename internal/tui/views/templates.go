package views

import "github.com/LucasionGS/webman/internal/tui/ui"

// NewTemplates creates the Templates view (a placeholder until its service lands).
func NewTemplates(ctx ui.Context) ui.View {
	return newPlaceholder(ctx, "templates", "Templates",
		"Project templates for new sites: availability, missing dependencies and rendering.",
		"List templates from built-in, local and git sources",
		"Create a site from a template (the n key in Sites)")
}

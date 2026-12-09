// Package views holds one file per sidebar view. Each view is a struct
// implementing ui.View, built by a NewX(ctx ui.Context) constructor.
// Views import ui and app (for service types); never tui or cli.
package views

import "github.com/LucasionGS/webman/internal/tui/ui"

// All returns the sidebar views in display order. Extension point: add a new view here.
func All(ctx ui.Context) []ui.View {
	return []ui.View{
		NewDashboard(ctx),
		NewSites(ctx),
		NewLogs(ctx),
		NewCerts(ctx),
		NewDNS(ctx),
		NewDatabases(ctx),
		NewTemplates(ctx),
		NewHistory(ctx),
		NewSettings(ctx),
	}
}

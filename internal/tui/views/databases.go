package views

import "github.com/LucasionGS/webman/internal/tui/ui"

// NewDatabases creates the Databases view (a placeholder until its service lands).
func NewDatabases(ctx ui.Context) ui.View {
	return newPlaceholder(ctx, "databases", "Databases",
		"A MySQL/MariaDB client: profiles, browsing, queries and admin tasks.",
		"Profiles, then databases and tables in a tree",
		"Paged row grid with inline edit and an SQL preview before commit",
		"SQL editor with history, dump and import")
}

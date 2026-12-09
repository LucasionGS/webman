package views

import "github.com/LucasionGS/webman/internal/tui/ui"

// NewLogs creates the Logs view (a placeholder until its service lands).
func NewLogs(ctx ui.Context) ui.View {
	return newPlaceholder(ctx, "logs", "Logs",
		"Read and follow nginx access and error logs with a live filter bar, plus request statistics.",
		"Live tail of a site's access and error logs",
		"Filter by status, path, IP and time range",
		"Stats tab: top paths, IPs and status codes")
}

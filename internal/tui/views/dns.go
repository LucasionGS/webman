package views

import "github.com/LucasionGS/webman/internal/tui/ui"

// NewDNS creates the DNS view (a placeholder until its service lands).
func NewDNS(ctx ui.Context) ui.View {
	return newPlaceholder(ctx, "dns", "DNS",
		"Manage DNS records through a provider such as Cloudflare.",
		"Browse zones and records, add and edit records",
		"Point a new site at this server's public IP")
}

package views

import "github.com/LucasionGS/webman/internal/tui/ui"

// NewCerts creates the Certs view (a placeholder until its service lands).
func NewCerts(ctx ui.Context) ui.View {
	return newPlaceholder(ctx, "certs", "Certs",
		"Certbot certificates: status, expiry and issuing for your sites.",
		"List lineages with days left and the sites that use them",
		"Issue, renew and delete certificates (streamed output)")
}

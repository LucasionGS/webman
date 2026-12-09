package views

import (
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// evidenceText renders the first evidence entry as a short "Detected from ..." sentence.
func evidenceText(ev []analyze.Evidence, found bool) string {
	if len(ev) == 0 {
		return "No evidence recorded"
	}
	x := ev[0]
	loc := x.Source
	if x.Line > 0 {
		loc = fmt.Sprintf("%s:%d", x.Source, x.Line)
	}
	if !found {
		if x.Detail != "" {
			return "Not detected, using the default (" + x.Detail + ")"
		}
		return "Not detected, using the default"
	}
	if x.Detail != "" {
		return fmt.Sprintf("Detected from %s: %s", loc, x.Detail)
	}
	return "Detected from " + loc
}

// valueLines formats one detected value with its evidence underneath.
func valueLines[T any](t *ui.Theme, label string, v analyze.Value[T], width int) []string {
	text := fmt.Sprint(v.Value)
	if text == "" {
		text = "-"
	}
	if !v.Found {
		text = t.Muted.Render(text + " (default)")
	}
	lines := []string{ui.Truncate("  "+t.Muted.Render(ui.PadRight(label, 16))+text, width)}
	if len(v.Evidence) > 0 {
		lines = append(lines, ui.Truncate("    "+t.Muted.Render("↳ "+evidenceText(v.Evidence, v.Found)), width))
	}
	return lines
}

// analysisLines renders a full analysis (what `webman analyze` prints) with evidence for every value.
func analysisLines(t *ui.Theme, r *analyze.Result, width int) []string {
	var lines []string
	section := func(title string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, t.Title.Render(title))
	}
	plain := func(label, value string) {
		lines = append(lines, "  "+t.Muted.Render(ui.PadRight(label, 16))+value)
	}

	section("System")
	plain("OS", fmt.Sprintf("%s (%s)", r.OS.PrettyName, r.OS.Family))

	section("nginx")
	plain("Installed", ui.YesNo(r.Nginx.Installed))
	if !r.Nginx.Installed && r.Nginx.InstallHint != "" {
		plain("Install with", r.Nginx.InstallHint)
	}
	lines = append(lines, valueLines(t, "Binary", r.Nginx.Binary, width)...)
	lines = append(lines, valueLines(t, "Version", r.Nginx.Version, width)...)
	lines = append(lines, valueLines(t, "Config", r.Nginx.ConfPath, width)...)
	lines = append(lines, valueLines(t, "Service", r.Nginx.Service, width)...)
	source := "config files"
	if r.Nginx.UsedDump {
		source = "nginx -T"
	}
	plain("Parsed from", source)

	section("Layout")
	lines = append(lines, valueLines(t, "Layout", r.Layout.Layout, width)...)
	lines = append(lines, valueLines(t, "Available dir", r.Layout.AvailableDir, width)...)
	lines = append(lines, valueLines(t, "Enabled dir", r.Layout.EnabledDir, width)...)
	lines = append(lines, valueLines(t, "Sites dir", r.Layout.SitesDir, width)...)
	lines = append(lines, valueLines(t, "Included", r.Layout.Included, width)...)
	lines = append(lines, valueLines(t, "File naming", r.Layout.Naming, width)...)

	section("New sites")
	lines = append(lines, valueLines(t, "Web root", r.WebRoot, width)...)
	lines = append(lines, valueLines(t, "Access log", r.AccessPattern, width)...)
	lines = append(lines, valueLines(t, "Error log", r.ErrorPattern, width)...)
	lines = append(lines, valueLines(t, "User", r.User, width)...)
	lines = append(lines, valueLines(t, "Group", r.Group, width)...)

	section("PHP-FPM")
	lines = append(lines, valueLines(t, "Latest", r.PHP.Latest, width)...)
	lines = append(lines, valueLines(t, "Socket pattern", r.PHP.SocketPattern, width)...)

	section("Certbot")
	plain("Installed", ui.YesNo(r.Certbot.Installed))
	lines = append(lines, valueLines(t, "Binary", r.Certbot.Binary, width)...)
	plain("Certificates", fmt.Sprint(r.Certbot.Certs))
	lines = append(lines, valueLines(t, "Renew timer", r.Certbot.RenewTimer, width)...)
	lines = append(lines, valueLines(t, "Email", r.Certbot.Email, width)...)

	section("MariaDB/MySQL")
	lines = append(lines, valueLines(t, "Running", r.MySQL.Running, width)...)
	lines = append(lines, valueLines(t, "Socket", r.MySQL.Socket, width)...)
	lines = append(lines, valueLines(t, "Client", r.MySQL.Client, width)...)
	lines = append(lines, valueLines(t, "Dump tool", r.MySQL.DumpTool, width)...)

	if len(r.Servers) > 0 {
		section(fmt.Sprintf("Server blocks (%d)", len(r.Servers)))
		for _, s := range r.Servers {
			names := strings.Join(s.ServerNames, " ")
			if names == "" {
				names = "-"
			}
			lines = append(lines, ui.Truncate(fmt.Sprintf("  %s:%d  %s  %s", s.File, s.Line, names, s.Root), width))
		}
	}
	if len(r.Suggestions) > 0 {
		section("Suggestions")
		for _, s := range r.Suggestions {
			lines = append(lines, ui.Wrap("  "+s.Message, width)...)
		}
	}
	if len(r.Warnings) > 0 {
		section("Warnings")
		for _, w := range r.Warnings {
			lines = append(lines, ui.Wrap(t.Warn.Render("  ! ")+w, width)...)
		}
	}
	return lines
}

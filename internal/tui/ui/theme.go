package ui

import (
	"charm.land/lipgloss/v2"
)

// Theme holds every style the TUI uses. Views never create ad-hoc colours;
// add a field here instead.
type Theme struct {
	Dark bool

	// Layout
	Sidebar       lipgloss.Style
	SidebarItem   lipgloss.Style
	SidebarActive lipgloss.Style
	Main          lipgloss.Style
	StatusBar     lipgloss.Style
	HelpBar       lipgloss.Style
	Modal         lipgloss.Style

	// Text
	Title  lipgloss.Style
	Muted  lipgloss.Style
	OK     lipgloss.Style
	Warn   lipgloss.Style
	Error  lipgloss.Style
	Accent lipgloss.Style

	// Tables
	Header   lipgloss.Style
	Selected lipgloss.Style
}

// NewTheme builds the theme for a dark or light terminal background.
func NewTheme(dark bool) *Theme {
	// TODO(builder): palette via lipgloss.LightDark(dark).
	return &Theme{Dark: dark}
}

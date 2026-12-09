package ui

import (
	"charm.land/lipgloss/v2"
)

// Theme holds every style the TUI uses. Views never create ad-hoc colours;
// add a field here instead.
type Theme struct {
	Dark bool
	// Plain is true when colours are off (NO_COLOR, not a colour terminal). Styles then only use bold, faint and reverse.
	Plain bool

	// Layout
	Sidebar       lipgloss.Style
	SidebarItem   lipgloss.Style
	SidebarActive lipgloss.Style
	Main          lipgloss.Style
	StatusBar     lipgloss.Style
	HelpBar       lipgloss.Style
	Modal         lipgloss.Style
	Banner        lipgloss.Style
	Border        lipgloss.Style

	// Text
	Title  lipgloss.Style
	Muted  lipgloss.Style
	OK     lipgloss.Style
	Warn   lipgloss.Style
	Error  lipgloss.Style
	Accent lipgloss.Style
	Key    lipgloss.Style // key names in the help bar

	// Tables
	Header   lipgloss.Style
	Selected lipgloss.Style
}

// NewTheme builds the theme for a dark or light terminal background.
func NewTheme(dark bool) *Theme {
	ld := lipgloss.LightDark(dark)
	var (
		accent = ld(lipgloss.Color("#0369A1"), lipgloss.Color("#7DD3FC"))
		ok     = ld(lipgloss.Color("#15803D"), lipgloss.Color("#86EFAC"))
		warn   = ld(lipgloss.Color("#B45309"), lipgloss.Color("#FCD34D"))
		bad    = ld(lipgloss.Color("#B91C1C"), lipgloss.Color("#FCA5A5"))
		muted  = ld(lipgloss.Color("#6B7280"), lipgloss.Color("#9CA3AF"))
		border = ld(lipgloss.Color("#9CA3AF"), lipgloss.Color("#4B5563"))
		selBG  = ld(lipgloss.Color("#BAE6FD"), lipgloss.Color("#1E3A5F"))
		barBG  = ld(lipgloss.Color("#E5E7EB"), lipgloss.Color("#1F2937"))
		barFG  = ld(lipgloss.Color("#1F2937"), lipgloss.Color("#E5E7EB"))
	)
	s := lipgloss.NewStyle
	return &Theme{
		Dark:          dark,
		Sidebar:       s(),
		SidebarItem:   s().Foreground(muted),
		SidebarActive: s().Bold(true).Foreground(accent),
		Main:          s(),
		StatusBar:     s().Background(barBG).Foreground(barFG),
		HelpBar:       s().Foreground(muted),
		Modal:         s().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 2),
		Banner:        s().Border(lipgloss.RoundedBorder()).BorderForeground(bad).Padding(0, 1),
		Border:        s().Foreground(border),
		Title:         s().Bold(true).Foreground(accent),
		Muted:         s().Foreground(muted),
		OK:            s().Foreground(ok),
		Warn:          s().Foreground(warn),
		Error:         s().Foreground(bad),
		Accent:        s().Foreground(accent),
		Key:           s().Bold(true).Foreground(accent),
		Header:        s().Bold(true).Foreground(muted),
		Selected:      s().Background(selBG).Bold(true),
	}
}

// NewPlainTheme builds the theme for terminals without colour: only bold,
// faint and reverse video carry meaning.
func NewPlainTheme() *Theme {
	s := lipgloss.NewStyle
	return &Theme{
		Plain:         true,
		Sidebar:       s(),
		SidebarItem:   s(),
		SidebarActive: s().Bold(true).Reverse(true),
		Main:          s(),
		StatusBar:     s().Reverse(true),
		HelpBar:       s().Faint(true),
		Modal:         s().Border(lipgloss.NormalBorder()).Padding(0, 2),
		Banner:        s().Border(lipgloss.NormalBorder()).Padding(0, 1),
		Border:        s().Faint(true),
		Title:         s().Bold(true),
		Muted:         s().Faint(true),
		OK:            s(),
		Warn:          s().Bold(true),
		Error:         s().Bold(true),
		Accent:        s().Bold(true),
		Key:           s().Bold(true),
		Header:        s().Bold(true).Underline(true),
		Selected:      s().Reverse(true),
	}
}

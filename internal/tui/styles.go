// Package tui implements the zettaw CLI terminal UI (Bubble Tea).
package tui

import "github.com/charmbracelet/lipgloss"

// Shared palette and styles for the CLI.
var (
	BrandColor   = lipgloss.Color("#7C5CFF") // zettaw violet
	AccentColor  = lipgloss.Color("#00D1B2") // teal accent
	DimColor     = lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#9CA3AF"}
	ErrorColor   = lipgloss.Color("#FF5C7C")
	SuccessColor = lipgloss.Color("#3DDC84")

	BannerStyle = lipgloss.NewStyle().
			Foreground(BrandColor).
			Bold(true)

	TitleStyle = lipgloss.NewStyle().
			Foreground(BrandColor).
			Bold(true)

	DimStyle = lipgloss.NewStyle().
			Foreground(DimColor)

	CodeStyle = lipgloss.NewStyle().
			Foreground(AccentColor).
			Bold(true)

	ErrorStyle = lipgloss.NewStyle().
			Foreground(ErrorColor)

	SuccessStyle = lipgloss.NewStyle().
			Foreground(SuccessColor)

	TabInactiveStyle = lipgloss.NewStyle().
				Foreground(DimColor)

	TabActiveStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FFFFFF")).
			Background(BrandColor).
			Bold(true)

	TabChosenStyle = lipgloss.NewStyle().
			Foreground(AccentColor)

	DividerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#C4B5FD", Dark: "#4C3A8F"})

	// Box is the single outer container: border + padding, no margin. Its
	// content is width-managed by the App View, so it stays responsive.
	Box = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.AdaptiveColor{Light: "#C4B5FD", Dark: "#4C3A8F"}).
		Padding(0, 2)
)

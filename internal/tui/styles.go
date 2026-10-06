// Package tui implements the zettaw CLI terminal UI (Bubble Tea).
package tui

import "github.com/charmbracelet/lipgloss"

// Shared palette and styles for the CLI.
var (
	BrandColor   = lipgloss.Color("#00D1B2") // zettaw cyan
	AccentColor  = lipgloss.Color("#3DDC84") // green accent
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

	// LinkStyle marks endpoint addresses: cyan, underlined — reads as a URL.
	LinkStyle = lipgloss.NewStyle().
			Foreground(BrandColor).
			Underline(true)

	TabInactiveStyle = lipgloss.NewStyle().
				Foreground(DimColor)

	TabActiveStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#0B1116")).
			Background(BrandColor).
			Bold(true)

	TabChosenStyle = lipgloss.NewStyle().
			Foreground(AccentColor)

	// SidebarItemActive highlights the cursor row in the sidebar: brand
	// background, negative left margin so the bar bleeds into the padding.
	SidebarItemActive = lipgloss.NewStyle().
				Foreground(lipgloss.Color("#0B1116")).
				Background(BrandColor).
				Bold(true).
				Padding(0, 1).
				MarginLeft(-2)

	DividerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#7BE8D8", Dark: "#0E7A6C"})

	// Box is the single outer container: border + padding, no margin. Its
	// content is width-managed by the App View, so it stays responsive.
	Box = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.AdaptiveColor{Light: "#7BE8D8", Dark: "#0E7A6C"}).
		Padding(0, 2)
)

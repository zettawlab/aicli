// layout.go renders the two-pane view: a left sidebar of menu options and a
// right pane with the selected tab's content side by side.
package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/zettawlab/aicli/internal/version"
)

const (
	// sidebarWidth is the fixed character width of the left pane, gaps
	// included (the item text is indented 2, plus a right-margin column).
	sidebarWidth = 22
	// minContentW is the floor for the right pane; sized to fit the models
	// table (name 22 + context 8 + bar 12 + price 7 + margins ≈ 60) without
	// wrapping; below this the boxed layout overflows gracefully.
	minContentW = 60
)

// useSidebar reports whether the terminal is wide enough for the
// two-pane layout; narrow terminals keep the stacked view. The layout is
// identical logged in or out — only the menu items and content differ.
func (a *App) useSidebar() bool {
	return !a.isNarrowTerminal()
}

// isNarrowTerminal reports whether the terminal is too small for the
// two-pane layout, in width or height.
func (a *App) isNarrowTerminal() bool {
	return a.width-boxChrome < sidebarWidth+minContentW || a.height < boxChromeV+paneMinRows+4
}

// viewSidebar renders the left pane: compact banner mark, the option menu,
// then the signed-in identity block pushed toward the bottom.
func (a *App) viewSidebar() string {
	var b strings.Builder

	b.WriteString(BannerStyle.Render("zettaw aicli") + "\n")
	// version here too: the heading with it hides on short terminals
	b.WriteString(DimStyle.Render(version.Short()) + "\n")

	b.WriteString("\n\n")
	// menu items two-space indented; the highlighted one gets the active
	// bar style, the chosen one the accent color
	for i, label := range TabLabels {
		if !a.optVisible(i) {
			continue
		}
		b.WriteString(strings.Repeat(" ", 2))
		switch {
		case i == a.sel && !a.focus:
			b.WriteString(SidebarItemActive.Render(label))
		case i == a.tab:
			b.WriteString(TabChosenStyle.Render(label))
		default:
			b.WriteString(TabInactiveStyle.Render(label))
		}
		b.WriteString("\n")
	}

	// identity block at the bottom of the sidebar
	if a.state == viewLoggedIn {
		if u := a.user; u != nil && a.userFullName() != "" {
			b.WriteString("\n  " + DimStyle.Render(a.userFullName()) + "\n")
			// several names do not fit the sidebar; the usage tab lists them
			if a.usage != nil && len(a.usage.Plans) > 1 {
				b.WriteString("  " + CodeStyle.Render(fmt.Sprintf("%d plans", len(a.usage.Plans))) + "\n")
			} else if name := a.planName(); name != "" {
				b.WriteString("  " + DimStyle.Render("plan "+CodeStyle.Render(name)) + "\n")
			} else if a.credit != nil {
				b.WriteString("  " + DimStyle.Render("credit "+CodeStyle.Render(money(a.credit.Balance, a.credit.Currency))) + "\n")
			}
		}
	} else if a.state == viewPolling {
		frame := spinnerFrames[0]
		if a.login != nil {
			frame = spinnerFrames[a.login.spinner.frame%len(spinnerFrames)]
		}
		b.WriteString("\n" + BrandSpinner(frame) + DimStyle.Render("  waiting…") + "\n")
	}

	// footer hint: reflects which pane holds focus
	b.WriteString("\n")
	switch {
	case a.quitArmed:
		b.WriteString(ErrorStyle.Render("q again → quit"))
	case a.focus:
		b.WriteString(DimStyle.Render("← menu\n↑ ↓ item\nq quit"))
	default:
		b.WriteString(DimStyle.Render("→ open\n↑ ↓ move\nq quit"))
	}

	return strings.TrimSuffix(b.String(), "\n")
}

// SidebarPane styles the left column: right accent border, a little padding.
// Applied once, over the height-filling raw content.
var SidebarPane = lipgloss.NewStyle().
	Border(lipgloss.NormalBorder(), false, true, false, false).
	BorderForeground(DividerStyle.GetForeground()).
	PaddingRight(1).
	Width(sidebarWidth - 1)

// HeaderBox is the standalone top heading box full of the banner logo.
var HeaderBox = lipgloss.NewStyle().
	Border(lipgloss.RoundedBorder()).
	BorderForeground(DividerStyle.GetForeground()).
	Padding(0, 2)

// PaneBox frames the sidebar+content pane area below the heading.
var PaneBox = lipgloss.NewStyle().
	Border(lipgloss.RoundedBorder()).
	BorderForeground(DividerStyle.GetForeground())

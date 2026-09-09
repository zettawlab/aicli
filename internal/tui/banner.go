package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Banner is the zettaw code ASCII logo shown at startup.
// Keep in sync with banner.txt at the repo root.
const Banner = `▀▀█ █▀▀ ▀█▀ ▀█▀ █▀█ █   █      █▀▀ █▀█ █▀▄ █▀▀
█▀▀ █▀   █   █  █▀█ █ █ █      █   █ █ █ █ █▀
▀▀▀ ▀▀▀  ▀   ▀  ▀ ▀ ▀▀▀▀▀      ▀▀▀ ▀▀▀ ▀▀  ▀▀▀`

// Tagline shown beneath the banner.
const Tagline = "connect your ai coding agents"

// TabLabels are the options listed beneath the banner, in tab-index order.
// Order must match the tab* constants in app.go.
var TabLabels = []string{"dashboard", "login", "usage", "models", "launch claude"}

// OptionList renders the options vertically:
//
//	▸ dashboard      highlighted option (moves with tab/arrows)
//	  ● usage        chosen option (content shown below)
//	    models       other options
//
// sel is the highlighted option, active the one whose content is displayed.
func OptionList(sel, active int, w int) string {
	var b strings.Builder
	for i, label := range TabLabels {
		switch i {
		case sel:
			b.WriteString("  " + TabActiveStyle.Render("▸ "+label))
		case active:
			b.WriteString("  " + TabChosenStyle.Render("  ● "+label))
		default:
			b.WriteString("  " + TabInactiveStyle.Render("    "+label))
		}
		b.WriteString("\n")
	}
	row := strings.TrimSuffix(b.String(), "\n")
	if w > lipgloss.Width(row) {
		return lipgloss.PlaceHorizontal(w, lipgloss.Center, row)
	}
	return row
}

// divider renders a horizontal section separator spanning w columns.
func divider(w int) string {
	return DividerStyle.Render(strings.Repeat("─", max(w, 1)))
}

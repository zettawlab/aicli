package tui

import (
	"strings"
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
var TabLabels = []string{"login", "usage", "models", "api keys", "launch claude", "logout", "quit"}

// OptionList renders the options vertically, left-aligned:
//
//	▸ dashboard      highlighted option (moves with tab/arrows, bg highlight)
//	  usage          chosen option (content shown below)
//	    models       other options
//
// sel is the highlighted option, active the one whose content is displayed.
// visible decides which options appear (e.g. logout only when signed in).
func OptionList(sel, active int, visible func(int) bool) string {
	var b strings.Builder
	for i, label := range TabLabels {
		if visible != nil && !visible(i) {
			continue
		}
		line := " " + label + "  "
		switch i {
		case sel:
			b.WriteString(TabActiveStyle.Render(line))
		case active:
			b.WriteString(TabChosenStyle.Render(line))
		default:
			b.WriteString(TabInactiveStyle.Render(line))
		}
		b.WriteString("\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// divider renders a horizontal section separator spanning w columns.
func divider(w int) string {
	return DividerStyle.Render(strings.Repeat("─", max(w, 1)))
}

package tui

import (
	"strings"
)

// Banner is the zettaw.ai ASCII logo shown at startup.
// Keep in sync with banner.txt at the repo root.
const Banner = `▀▀█ █▀▀ ▀█▀ ▀█▀ █▀█ █   █   █▀█ ▀
█▀▀ █▀   █   █  █▀█ █ █ █ ▄ █▀█ █
▀▀▀ ▀▀▀  ▀   ▀  ▀ ▀ ▀▀▀▀▀ ▀ ▀ ▀ ▀`

// Tagline shown beneath the banner.
const Tagline = "connect your ai coding agents"

// TabLabels are the options listed beneath the banner, in tab-index order.
// Order must match the tab* constants in app.go.
var TabLabels = []string{"login", "usage", "packages", "models", "api key", "agents", "cache", "logout", "quit"}

// optionRow renders the options side by side, wrapped to w columns. sel is the
// highlighted option, active the one whose content is displayed; visible
// decides which options appear (e.g. logout only when signed in).
func optionRow(sel, active, w int, visible func(int) bool) string {
	var b strings.Builder
	used := 0
	for i, label := range TabLabels {
		if !visible(i) {
			continue
		}
		item := " " + label + " "
		if used > 0 && used+len(item) > w {
			b.WriteString("\n")
			used = 0
		}
		used += len(item)
		switch i {
		case sel:
			b.WriteString(TabActiveStyle.Render(item))
		case active:
			b.WriteString(TabChosenStyle.Render(item))
		default:
			b.WriteString(TabInactiveStyle.Render(item))
		}
	}
	return b.String()
}

// divider renders a horizontal section separator spanning w columns.
func divider(w int) string {
	return DividerStyle.Render(strings.Repeat("─", max(w, 1)))
}

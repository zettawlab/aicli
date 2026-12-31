// layout.go renders the two-pane view: a left sidebar of menu options and a
// right pane with the selected tab's content side by side.
package tui

import (
	"fmt"
	"slices"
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
	return a.width-boxChrome < sidebarWidth+minContentW || a.height < frameRows+paneMinRows
}

// menuRows is how many rows the options take above the content; the sidebar
// takes none.
func (a *App) menuRows() int {
	if a.useSidebar() {
		return 0
	}
	return strings.Count(a.menuRow(), "\n") + 1 + 1 // and the divider below it
}

// menuRow is the menu of the stacked layout.
func (a *App) menuRow() string {
	return optionRow(a.selForView(), a.tabForView(), a.innerWidth(), a.optVisible)
}

// innerWidth is the columns available inside the border and padding; floored
// so the box overflows instead of squashing on very narrow terminals.
func (a *App) innerWidth() int { return max(a.width-boxChrome, minInner) }

const (
	// frameRows is what the box takes besides heading, menu and content: two
	// borders, the dividers around the content, and the footer.
	frameRows = 5
	// headingRows is the heading: banner (3), blank, tagline, and two lines of
	// status. Its divider is the one above the menu or the content.
	headingRows = 7
	// paneMinRows is the least content worth keeping the heading for. It fits
	// the bare sidebar menu.
	paneMinRows = 9
)

// showHeading reports whether the banner fits above a usable pane.
func (a *App) showHeading() bool {
	return a.height-frameRows-a.menuRows()-headingRows >= paneMinRows
}

// paneHeight is the number of rows the content gets.
func (a *App) paneHeight() int {
	h := a.height - frameRows - a.menuRows()
	if a.showHeading() {
		h -= headingRows
	}
	return max(h, 3)
}

// View implements tea.Model: one bordered box with the heading, the menu
// beside the content (above it on narrow terminals), and the footer. It is
// never taller than the terminal, which would push its top off-screen.
func (a *App) View() string {
	inner := a.innerWidth()
	var parts []string
	if a.showHeading() {
		parts = append(parts, a.viewHeading())
	}
	parts = append(parts, divider(inner))
	if a.useSidebar() {
		w, h := a.contentWidth(), a.paneHeight()
		left := SidebarPane.Render(lipgloss.NewStyle().Height(h).Render(a.viewSidebar(h)))
		right := lipgloss.NewStyle().Width(w).Render(a.viewPane())
		parts = append(parts, lipgloss.JoinHorizontal(lipgloss.Top, left, right))
	} else {
		parts = append(parts, a.menuRow(), divider(inner), a.viewPane())
	}
	parts = append(parts, divider(inner), lipgloss.NewStyle().MaxWidth(inner).Render(a.footerHint()))
	return Box.Render(strings.Join(parts, "\n"))
}

// viewHeading is the banner, the tagline and two status lines.
func (a *App) viewHeading() string {
	lines := []string{
		BannerStyle.Render(Banner),
		a.updateLine(), // blank without an update
		DimStyle.Render(Tagline+" — ") + CodeStyle.Render("zettaw.ai") + DimStyle.Render(" · "+version.Short()),
		a.headerMetaLine(),
	}
	return lipgloss.NewStyle().MaxWidth(a.innerWidth()).Render(strings.Join(lines, "\n"))
}

// paneLines is the content wrapped to the pane. When it is too tall, blank
// lines go first.
func (a *App) paneLines() []string {
	lines := strings.Split(wrapLines(a.viewContent(), a.contentWidth()), "\n")
	if len(lines) > a.paneHeight() {
		lines = slices.DeleteFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "" })
	}
	return lines
}

// viewPane renders the content in paneHeight rows. What still does not fit is
// reached with pgup and pgdown; the last row then says so.
func (a *App) viewPane() string {
	lines, h := a.paneLines(), a.paneHeight()
	if len(lines) <= h {
		return strings.Join(lines, "\n")
	}
	from := min(a.scroll, len(lines)-(h-1))
	to := from + h - 1
	more := DimStyle.Render(fmt.Sprintf("pgup/pgdn · rows %d–%d of %d", from+1, to, len(lines)))
	return strings.Join(append(lines[from:to:to], more), "\n")
}

// scrollPane moves the content by a page, down for dir 1 and up for dir -1.
func (a *App) scrollPane(dir int) {
	page := a.paneHeight() - 1
	a.scroll = max(min(a.scroll+dir*page, len(a.paneLines())-page), 0)
}

// viewSidebar renders the left pane in h rows: a small title, the menu, who is
// signed in, and key hints. Everything but the menu gives way when h is short,
// what is also shown elsewhere first.
func (a *App) viewSidebar(h int) string {
	title := []string{BannerStyle.Render("zettaw aicli"), DimStyle.Render(version.Short())}
	if a.newVersion != "" && !a.showHeading() {
		title[1] = WarnStyle.Render(a.newVersion + " is out")
	}
	var menu []string
	for i, label := range TabLabels {
		if !a.optVisible(i) {
			continue
		}
		style := TabInactiveStyle
		switch {
		case i == a.sel && !a.focus:
			style = SidebarItemActive
		case i == a.tab:
			style = TabChosenStyle
		}
		menu = append(menu, "  "+style.Render(label))
	}
	who := a.sidebarStatus()
	hints := []string{DimStyle.Render("→ open"), DimStyle.Render("↑ ↓ move"), DimStyle.Render("q quit")}
	switch {
	case a.quitArmed:
		hints = []string{ErrorStyle.Render("q again → quit")}
	case a.focus:
		hints[0], hints[1] = DimStyle.Render("← menu"), DimStyle.Render("↑ ↓ item")
	}

	// the footer repeats the hints, and the heading the title
	drop := []*[]string{&hints, &title, &who}
	if !a.showHeading() {
		drop = []*[]string{&hints, &who, &title}
	}
	for {
		var out []string
		rows := 0
		for _, part := range [][]string{title, menu, who, hints} {
			if len(part) == 0 {
				continue
			}
			if rows > 0 {
				out = append(out, "")
			}
			out = append(out, part...)
			rows = len(out)
		}
		if len(out) <= h || len(drop) == 0 {
			// a long name or version must not wrap onto another row
			return lipgloss.NewStyle().MaxWidth(sidebarWidth - 2).Render(strings.Join(out, "\n"))
		}
		*drop[0], drop = nil, drop[1:]
	}
}

// sidebarStatus is who is signed in and what pays for their requests, or that
// the login is waiting for approval.
func (a *App) sidebarStatus() []string {
	switch {
	case a.state == viewPolling:
		frame := spinnerFrames[0]
		if a.login != nil {
			frame = spinnerFrames[a.login.spinner.frame%len(spinnerFrames)]
		}
		return []string{BrandSpinner(frame) + DimStyle.Render("  waiting…")}
	case a.state != viewLoggedIn || a.userFullName() == "":
		return nil
	}
	out := []string{"  " + DimStyle.Render(a.userFullName())}
	// several names do not fit the sidebar; the usage tab lists them
	if a.usage != nil && len(a.usage.Packages) > 1 {
		return append(out, "  "+CodeStyle.Render(fmt.Sprintf("%d packages", len(a.usage.Packages))))
	}
	if name := a.packageName(); name != "" {
		return append(out, "  "+CodeStyle.Render(name)) // no room for a label
	}
	if a.credit != nil {
		return append(out, "  "+DimStyle.Render("credit ")+CodeStyle.Render(money(a.credit.Balance, a.credit.Currency)))
	}
	return out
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

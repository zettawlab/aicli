// ui.go holds shared view helpers: label/value rows, the transient footer
// notice, usage bars, and duration formatting.
package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// kvLabelW is the label column width shared by every label/value row, so
// all tabs line up the same way.
const kvLabelW = 11

// kv writes one "  label      value" row.
func kv(b *strings.Builder, label, value string) {
	fmt.Fprintf(b, "  %s %s\n", DimStyle.Render(pad(label, kvLabelW)), value)
}

// noticeDuration is how long a footer notice stays up.
const noticeDuration = 4 * time.Second

// noticeExpiredMsg clears the notice it was scheduled for (gen matches).
type noticeExpiredMsg struct{ gen int }

// flash shows a transient footer notice; isErr renders it as an error.
func (a *App) flash(text string, isErr bool) tea.Cmd {
	a.notice = text
	a.noticeErr = isErr
	a.noticeGen++
	gen := a.noticeGen
	return tea.Tick(noticeDuration, func(time.Time) tea.Msg {
		return noticeExpiredMsg{gen: gen}
	})
}

// noticeLine renders the current notice, or "" when none.
func (a *App) noticeLine() string {
	if a.notice == "" {
		return ""
	}
	if a.noticeErr {
		return ErrorStyle.Render("✗ " + a.notice)
	}
	return SuccessStyle.Render("✓ " + a.notice)
}

// copyFlash copies text to the clipboard and returns the matching notice.
func (a *App) copyFlash(text, what string) tea.Cmd {
	if copyToClipboard(text) {
		return a.flash(what+" copied to clipboard", false)
	}
	return a.flash(what+" sent to terminal clipboard (OSC 52)", false)
}

// usageBar renders a 0–100 percentage as a bar colored by how full it is:
// green below 70%, amber to 90%, red above.
func usageBar(pct float64, slots int) string {
	pct = min(max(pct, 0), 100)
	filled := int(pct/100*float64(slots) + 0.5)
	if pct > 0 && filled == 0 {
		filled = 1
	}
	style := SuccessStyle
	switch {
	case pct >= 90:
		style = ErrorStyle
	case pct >= 70:
		style = WarnStyle
	}
	return style.Render(strings.Repeat("▰", filled)) +
		DimStyle.Render(strings.Repeat("▱", slots-filled))
}

// pctStyle colors a percentage with the same thresholds as usageBar.
func pctStyle(pct float64) string {
	s := fmt.Sprintf("%5.1f%%", pct)
	switch {
	case pct >= 90:
		return ErrorStyle.Render(s)
	case pct >= 70:
		return WarnStyle.Render(s)
	}
	return s
}

// until renders the time left before t: "45m", "2h 14m", "3d 4h";
// "now" once passed.
func until(t time.Time) string {
	d := time.Until(t).Round(time.Minute)
	if d <= 0 {
		return "now"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// listMinRows is the fewest rows a scrolled list keeps next to its details.
const listMinRows = 3

// listWindow returns the range of n rows to show in size lines, keeping sel in
// view.
func listWindow(n, sel, size int) (from, to int) {
	size = max(size, 1)
	if n <= size {
		return 0, n
	}
	from = min(max(sel-size/2, 0), n-size)
	return from, from + size
}

// listRange names the rows a scrolled list shows: "↑↓ 4–9 of 16".
func listRange(from, to, n int) string {
	return fmt.Sprintf("↑↓ %d–%d of %d", from+1, to, n)
}

// clipLines keeps the first n lines of s, ending in "…" when it cuts any.
func clipLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(append(lines[:n-1:n-1], DimStyle.Render("  …")), "\n")
}

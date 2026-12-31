package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/rtk"
)

// fullApp is a signed-in app with enough data to overflow a short terminal.
func fullApp(t *testing.T) *App {
	t.Helper()
	a := packagesApp(t)
	a.user = &auth.UserInfo{Name: "A Person With Quite A Long Name"}
	a.usage = parseUsage(t, usageJSON("null"))
	a.credit = &auth.Credit{Balance: 5, Currency: "USD"}
	a.cache.status = &rtk.Status{}
	for i := range 16 {
		price := float64(20 - i)
		m := auth.Model{ID: fmt.Sprintf("m-%d", i), Name: fmt.Sprintf("Model %d", i), ContextWindow: 1_000_000}
		m.Pricing.InputPrice, m.Pricing.OutputPrice = &price, &price
		a.models = append(a.models, m)
	}
	for i := range 8 {
		a.packages.catalog = append(a.packages.catalog, auth.Package{ID: fmt.Sprint(i), Name: "Extra", Price: 10, PeriodDays: 20,
			Description: strings.Repeat("words ", 25), Features: []string{strings.Repeat("feature ", 15), "two", "three"}})
	}
	return a
}

func TestViewFitsTerminal(t *testing.T) {
	a := fullApp(t)
	for _, w := range []int{60, 80, 88, 100, 140} {
		for h := 14; h <= 50; h++ {
			a.width, a.height = w, h
			for tab := range TabLabels {
				a.tab, a.sel = tab, tab
				for _, focus := range []bool{true, false} {
					a.focus = focus
					out := a.View()
					if got := lipgloss.Height(out); got > h {
						t.Errorf("%dx%d %s: %d rows", w, h, TabLabels[tab], got)
					}
					if got := lipgloss.Width(out); got > w {
						t.Errorf("%dx%d %s: %d columns", w, h, TabLabels[tab], got)
					}
					for _, l := range TabLabels {
						if !strings.Contains(out, l) {
							t.Errorf("%dx%d %s: the menu lacks %q", w, h, TabLabels[tab], l)
						}
					}
					if h >= 24 && !strings.Contains(out, "▀▀█ █▀▀") {
						t.Errorf("%dx%d %s: no banner", w, h, TabLabels[tab])
					}
				}
			}
		}
	}
}

func TestListsKeepCursorInView(t *testing.T) {
	a := fullApp(t)
	for _, size := range [][2]int{{80, 24}, {100, 24}, {100, 16}} {
		a.width, a.height = size[0], size[1]
		for tab, n := range map[int]int{tabModels: len(a.models), tabPackages: len(a.packages.rows())} {
			a.tab, a.sel = tab, tab
			for i := range n {
				a.modelSel, a.packages.sel = i, i%len(a.packages.rows())
				if out := a.View(); !strings.Contains(out, "▸") {
					t.Fatalf("%v %s: row %d is out of view:\n%s", size, TabLabels[tab], i, out)
				}
			}
		}
	}
}

func TestPagingReachesTheEnd(t *testing.T) {
	a := fullApp(t)
	a.width, a.height, a.tab, a.sel = 80, 17, tabAgents, tabAgents
	const last = "enter launches"
	if strings.Contains(a.View(), last) {
		t.Fatal("the agents tab fits; the test needs a shorter terminal")
	}
	for range 5 {
		press(a, "pgdown")
	}
	if out := a.View(); !strings.Contains(out, last) {
		t.Errorf("paging down never shows the last line:\n%s", out)
	}
	press(a, "down")
	if a.scroll != 0 {
		t.Error("moving the cursor keeps the page scrolled")
	}
}

func TestAutoRenewQuestionIsNotCut(t *testing.T) {
	a := fullApp(t)
	for _, size := range [][2]int{{80, 24}, {88, 24}, {100, 24}} {
		a.width, a.height, a.packages.confirm = size[0], size[1], nil
		press(a, "enter")
		wantIn(t, strings.ReplaceAll(a.viewPane(), "\n", " "), "Claude Lite?", "charged $12", "short now", "the package ends.")
	}
}

func TestExtraUsageQuestionFits(t *testing.T) {
	a := fullApp(t)
	on := true
	a.askExtra, a.chosen = &on, "m-0"
	for _, w := range []int{60, 80, 88, 100} {
		for _, h := range []int{18, 24, 30} {
			for _, tab := range []int{tabUsage, tabModels} {
				a.width, a.height, a.tab, a.sel = w, h, tab, tab
				if out := a.View(); lipgloss.Height(out) > h || lipgloss.Width(out) > w {
					t.Errorf("%dx%d %s does not fit:\n%s", w, h, TabLabels[tab], out)
				}
				lines := a.paneLines()
				if n := a.paneHeight(); len(lines) > n {
					lines = lines[:n-1] // what shows without paging
				}
				wantIn(t, strings.Join(lines, " "), "turn extra usage on?", "no monthly limit.")
			}
		}
	}
}

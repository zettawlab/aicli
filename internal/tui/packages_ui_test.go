package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/zettawlab/aicli/internal/auth"
)

// packagesApp is an app on the focused packages tab: Claude Lite held (auto-renew
// off), Old Package held but no longer sold, Codex Lite on sale, Mimo sold out.
func packagesApp(t *testing.T) *App {
	t.Helper()
	ends := time.Now().Add(76*time.Hour + 20*time.Second).UTC().Format(time.RFC3339)
	var subs []auth.Subscription
	var catalog []auth.Package
	for body, out := range map[string]any{
		`[{"id":"s1","package_id":"claude-lite","package_name":"Claude Lite","price_amount":10,"price_currency":"USD","period_days":20,"allowance_count":5,"refill_hours":5,
		   "concurrent_requests":10,"ends_at":"` + ends + `","auto_renew":false,
		   "renewal":{"price":12,"currency":"USD","shortfall":4.5,"outlook":"auto_renew_off"}},
		  {"id":"s2","package_id":"old","package_name":"Old Package","price_amount":57,"price_currency":"USD","period_days":90,"allowance_count":1,"refill_hours":null,
		   "concurrent_requests":5,"ends_at":"` + ends + `","auto_renew":false,
		   "renewal":{"price":0,"currency":"USD","shortfall":0,"outlook":"package_unavailable"}}]`: &subs,
		`[{"id":"claude-lite","name":"Claude Lite","period_days":20,"price":12,"currency":"USD","limits":{"concurrent_requests":10,"allowed_models":["claude-opus-5-6"]}},
		  {"id":"codex-lite","name":"Codex Lite","description":"OpenAI models.","period_days":20,"price":10,"currency":"USD","features":["3x usage"],
		   "limits":{"concurrent_requests":10,"allowed_models":["gpt-5-6"]}},
		  {"id":"mimo","name":"Mimo Lite","period_days":30,"price":10,"currency":"USD","sold_out":true,"limits":{"concurrent_requests":5,"allowed_models":["mimo-v2-6-pro"]}}]`: &catalog,
	} {
		if err := json.Unmarshal([]byte(body), out); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{auth: &auth.Client{}, state: viewLoggedIn, tab: tabPackages, sel: tabPackages, focus: true, width: 120, height: 40}
	a.packages.loaded(catalog, subs, nil)
	return a
}

func press(a *App, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "pgdown":
			msg = tea.KeyMsg{Type: tea.KeyPgDown}
		}
		a.Update(msg)
	}
}

func wantIn(t *testing.T, out string, wants ...string) {
	t.Helper()
	// wrapping may break a phrase over two lines
	flat := strings.Join(strings.Fields(out), " ")
	for _, w := range wants {
		if !strings.Contains(flat, w) {
			t.Errorf("view lacks %q:\n%s", w, out)
		}
	}
}

func TestTabLabelsMatchTabs(t *testing.T) {
	if TabLabels[tabPackages] != "packages" || TabLabels[tabModels] != "models" || TabLabels[tabQuit] != "quit" || len(TabLabels) != tabQuit+1 {
		t.Errorf("TabLabels out of step with the tab constants: %v", TabLabels)
	}
}

func TestViewPackages(t *testing.T) {
	a := packagesApp(t)
	out := a.viewPackages()
	wantIn(t, out, "Claude Lite", "$10", "20 days", "ends in 3d 4h", "Old Package", "Codex Lite", "sold out",
		"claude-opus-5-6", "off — the package ends",
		"4 — full usage again, every 5 hours at most")
	if n := strings.Count(out, "Claude Lite"); n != 1 {
		t.Errorf("a held package is listed %d times:\n%s", n, out)
	}
	press(a, "down", "down")
	wantIn(t, a.viewPackages(), "OpenAI models.", "gpt-5-6", "3x usage")
}

func TestAutoRenewAsksFirst(t *testing.T) {
	a := packagesApp(t)
	press(a, "enter")
	if a.packages.confirm == nil || !a.packages.confirm.on || a.packages.saving {
		t.Fatalf("enter on a held package did not ask: %+v", a.packages)
	}
	wantIn(t, a.viewPackages(), "turn auto-renew on for Claude Lite?", "charged $12", "its resets are used up", "again within a day", "$4.5 short")
	press(a, "enter") // only y confirms
	if a.packages.saving {
		t.Fatal("enter confirmed the change")
	}
	press(a, "n")
	if a.packages.confirm != nil || a.packages.saving {
		t.Fatalf("n did not cancel: %+v", a.packages)
	}
	press(a, "enter", "y")
	if a.packages.confirm != nil || !a.packages.saving {
		t.Fatalf("y did not save: %+v", a.packages)
	}

	sub := *a.packages.sub("s1")
	sub.AutoRenew = true
	sub.Renewal = &auth.Renewal{Price: 12, Currency: "USD", Outlook: auth.RenewalWillRenew}
	a.Update(autoRenewMsg{sub: &sub})
	wantIn(t, a.viewPackages(), "renews in 3d 4h", "credit pays $12")
}

func TestUnsoldHeldPackageCannotRenew(t *testing.T) {
	a := packagesApp(t)
	press(a, "down", "enter")
	if a.packages.confirm != nil || !a.noticeErr {
		t.Errorf("offered to renew a package that is no longer sold: %+v", a.packages)
	}
}

func TestBuyOpensCheckout(t *testing.T) {
	a := packagesApp(t)
	var opened []string
	a.cfg.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	press(a, "down", "down", "enter") // Codex Lite
	press(a, "down", "enter")         // Mimo Lite, sold out
	if len(opened) != 1 || opened[0] != "/checkout/codex-lite" {
		t.Errorf("opened %v, want only the Codex Lite checkout", opened)
	}
}

func TestPackagesFitShortTerminals(t *testing.T) {
	a := packagesApp(t)
	for range 12 {
		a.packages.catalog = append(a.packages.catalog, auth.Package{ID: "x", Name: "Extra", Price: 10, PeriodDays: 20})
	}
	for a.packages.sel = range a.packages.rows() {
		a.height = 30
		if n := strings.Count(a.viewPackages(), "\n") + 1; n > a.paneHeight() {
			t.Errorf("row %d: %d lines in a pane of %d", a.packages.sel, n, a.paneHeight())
		}
		if !strings.Contains(a.viewPackages(), "▸") {
			t.Errorf("row %d: the cursor scrolled out of view", a.packages.sel)
		}
	}
}

func TestUsageShowsRenewal(t *testing.T) {
	a := &App{usage: parseUsage(t, usageJSON("null"))}
	a.packages.subs = []auth.Subscription{{ID: "1", AutoRenew: true, Renewal: &auth.Renewal{Outlook: auth.RenewalWillRenew}}}
	wantIn(t, a.viewUsage(), "renews in 3d 4h", "resets in 2h 14m")
}

func TestUsageShowsResets(t *testing.T) {
	at := func(d time.Duration) *time.Time { t := time.Now().Add(d + 20*time.Second); return &t }
	next, month := at(2*time.Hour), at(76*time.Hour)
	for name, c := range map[string]struct {
		pkg  auth.PackageUsage
		want string
	}{
		"one allowance": {auth.PackageUsage{Allowances: auth.Allowances{Number: 1, Total: 1}},
			"ends in 5d 0h |"},
		"next not ready": {auth.PackageUsage{Allowances: auth.Allowances{Number: 1, Total: 5, NextAt: next}},
			"ends in 5d 0h | 4 resets left · next one ready in 2h 0m"},
		"next ready": {auth.PackageUsage{Allowances: auth.Allowances{Number: 4, Total: 5, NextAt: at(-time.Hour)}},
			"ends in 5d 0h | 1 reset left · next one ready"},
		"waiting": {auth.PackageUsage{UsedPct: 100, ResetsAt: next, Allowances: auth.Allowances{Number: 2, Total: 5, NextAt: next}},
			"resets in 2h 0m | 3 resets left"},
		"last one": {auth.PackageUsage{Allowances: auth.Allowances{Number: 5, Total: 5}},
			"ends in 5d 0h | no resets left"},
		"long, in use": {auth.PackageUsage{ResetsAt: month, Allowances: auth.Allowances{Number: 1, Total: 3, NextAt: next}},
			"starts over in 3d 4h | 2 resets left · next one ready in 2h 0m"},
		"long, last one": {auth.PackageUsage{UsedPct: 100, ResetsAt: month, Allowances: auth.Allowances{Number: 3, Total: 3}},
			"starts over in 3d 4h | no resets left"},
		"long, one allowance": {auth.PackageUsage{ResetsAt: month, Allowances: auth.Allowances{Number: 1, Total: 1}},
			"resets in 3d 4h |"},
	} {
		c.pkg.EndsAt = *at(120 * time.Hour)
		if got := strings.TrimSpace(usageEnds(&c.pkg, false) + " | " + resetsLeft(&c.pkg)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	a := &App{usage: &auth.Usage{Packages: []auth.PackageUsage{{EndsAt: *month, Allowances: auth.Allowances{Number: 1, Total: 5, NextAt: next}}}}}
	wantIn(t, a.viewUsage(), "ends in 3d 4h", "4 resets left · next one ready in 2h 0m")
}

func TestUsageRowsDoNotWrap(t *testing.T) {
	a := fullApp(t)
	a.height, a.tab, a.sel = 40, tabUsage, tabUsage
	month := time.Now().Add(719 * time.Hour)
	a.usage.Packages[1].ResetsAt, a.usage.Packages[1].Allowances.Total = &month, 3
	a.usage.Packages[1].Package.Name = "A Package With A Long Name"
	for _, w := range []int{80, 88, 100, 140} {
		a.width = w
		for _, l := range strings.Split(a.viewUsage(), "\n") {
			if got := lipgloss.Width(l); strings.Contains(l, "% left") && got > a.contentWidth() {
				t.Errorf("width %d: a row of %d columns in %d:\n%s", w, got, a.contentWidth(), l)
			}
		}
	}
}

func TestResetsText(t *testing.T) {
	five := 5
	for want, c := range map[string]struct {
		split auth.AllowanceSplit
		days  int
	}{
		"":              {auth.AllowanceSplit{AllowanceCount: 1}, 20},
		"every 30 days": {auth.AllowanceSplit{AllowanceCount: 1}, 90},
		"2 — full usage again, every 5 hours at most; all again every 30 days": {
			auth.AllowanceSplit{AllowanceCount: 3, RefillHours: &five}, 90},
	} {
		if got := resetsText(c.split, c.days); got != want {
			t.Errorf("resetsText(%+v, %d) = %q, want %q", c.split, c.days, got, want)
		}
	}
}

func TestFreeModels(t *testing.T) {
	zero := 0.0
	free := auth.Model{ID: "glm-flash-free", Name: "GLM Flash Free"}
	free.Pricing.InputPrice, free.Pricing.OutputPrice = &zero, &zero

	holder := &App{usage: parseUsage(t, usageJSON("null")), models: []auth.Model{free}}
	if holder.payer(free) != auth.PayerFree || holder.needsPackage(free) {
		t.Error("a package holder is refused a free model that no package lists")
	}
	none := &App{usage: parseUsage(t, `{"packages":[],"credit":null}`), models: []auth.Model{free}}
	wantIn(t, none.viewModels(), "free", "needs package")
}

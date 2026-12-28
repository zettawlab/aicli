package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/aicli/internal/auth"
)

// plansApp is an app on the focused plans tab: Claude Lite held (auto-renew
// off), Old Plan held but no longer sold, Codex Lite on sale, Mimo sold out.
func plansApp(t *testing.T) *App {
	t.Helper()
	ends := time.Now().Add(76*time.Hour + 20*time.Second).UTC().Format(time.RFC3339)
	var subs []auth.Subscription
	var catalog []auth.Plan
	for body, out := range map[string]any{
		`[{"id":"s1","plan_id":"claude-lite","plan_name":"Claude Lite","price_amount":10,"price_currency":"USD","period_days":20,
		   "concurrent_requests":10,"ends_at":"` + ends + `","auto_renew":false,
		   "renewal":{"price":12,"currency":"USD","shortfall":4.5,"outlook":"auto_renew_off"}},
		  {"id":"s2","plan_id":"old","plan_name":"Old Plan","price_amount":57,"price_currency":"USD","period_days":90,
		   "concurrent_requests":5,"ends_at":"` + ends + `","auto_renew":false,
		   "renewal":{"price":0,"currency":"USD","shortfall":0,"outlook":"plan_unavailable"}}]`: &subs,
		`[{"id":"claude-lite","name":"Claude Lite","period_days":20,"price":12,"currency":"USD","limits":{"concurrent_requests":10,"allowed_models":["claude-opus-5-6"]}},
		  {"id":"codex-lite","name":"Codex Lite","description":"OpenAI models.","period_days":20,"price":10,"currency":"USD","features":["3x usage"],
		   "limits":{"concurrent_requests":10,"allowed_models":["gpt-5-6"]}},
		  {"id":"mimo","name":"Mimo Lite","period_days":30,"price":10,"currency":"USD","sold_out":true,"limits":{"concurrent_requests":5,"allowed_models":["mimo-v2-6-pro"]}}]`: &catalog,
	} {
		if err := json.Unmarshal([]byte(body), out); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{auth: &auth.Client{}, state: viewLoggedIn, tab: tabPlans, sel: tabPlans, focus: true, width: 120, height: 40}
	a.plans.loaded(catalog, subs, nil)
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
	if TabLabels[tabPlans] != "plans" || TabLabels[tabModels] != "models" || TabLabels[tabQuit] != "quit" || len(TabLabels) != tabQuit+1 {
		t.Errorf("TabLabels out of step with the tab constants: %v", TabLabels)
	}
}

func TestViewPlans(t *testing.T) {
	a := plansApp(t)
	out := a.viewPlans()
	wantIn(t, out, "Claude Lite", "$10", "20 days", "ends in 3d 4h", "Old Plan", "Codex Lite", "sold out",
		"claude-opus-5-6", "off — the plan ends")
	if n := strings.Count(out, "Claude Lite"); n != 1 {
		t.Errorf("a held plan is listed %d times:\n%s", n, out)
	}
	press(a, "down", "down")
	wantIn(t, a.viewPlans(), "OpenAI models.", "gpt-5-6", "3x usage")
}

func TestAutoRenewAsksFirst(t *testing.T) {
	a := plansApp(t)
	press(a, "enter")
	if a.plans.confirm == nil || !a.plans.confirm.on || a.plans.saving {
		t.Fatalf("enter on a held plan did not ask: %+v", a.plans)
	}
	wantIn(t, a.viewPlans(), "turn auto-renew on for Claude Lite?", "charged $12", "more than once a month", "$4.5 short")
	press(a, "enter") // only y confirms
	if a.plans.saving {
		t.Fatal("enter confirmed the change")
	}
	press(a, "n")
	if a.plans.confirm != nil || a.plans.saving {
		t.Fatalf("n did not cancel: %+v", a.plans)
	}
	press(a, "enter", "y")
	if a.plans.confirm != nil || !a.plans.saving {
		t.Fatalf("y did not save: %+v", a.plans)
	}

	sub := *a.plans.sub("s1")
	sub.AutoRenew = true
	sub.Renewal = &auth.Renewal{Price: 12, Currency: "USD", Outlook: auth.RenewalWillRenew}
	a.Update(autoRenewMsg{sub: &sub})
	wantIn(t, a.viewPlans(), "renews in 3d 4h", "credit pays $12")
}

func TestUnsoldHeldPlanCannotRenew(t *testing.T) {
	a := plansApp(t)
	press(a, "down", "enter")
	if a.plans.confirm != nil || !a.noticeErr {
		t.Errorf("offered to renew a plan that is no longer sold: %+v", a.plans)
	}
}

func TestBuyOpensCheckout(t *testing.T) {
	a := plansApp(t)
	var opened []string
	a.cfg.OpenURL = func(u string) error { opened = append(opened, u); return nil }
	press(a, "down", "down", "enter") // Codex Lite
	press(a, "down", "enter")         // Mimo Lite, sold out
	if len(opened) != 1 || opened[0] != "/checkout/codex-lite" {
		t.Errorf("opened %v, want only the Codex Lite checkout", opened)
	}
}

func TestPlansFitShortTerminals(t *testing.T) {
	a := plansApp(t)
	for range 12 {
		a.plans.catalog = append(a.plans.catalog, auth.Plan{ID: "x", Name: "Extra", Price: 10, PeriodDays: 20})
	}
	for a.plans.sel = range a.plans.rows() {
		a.height = 30
		if n := strings.Count(a.viewPlans(), "\n") + 1; n > a.paneHeight() {
			t.Errorf("row %d: %d lines in a pane of %d", a.plans.sel, n, a.paneHeight())
		}
		if !strings.Contains(a.viewPlans(), "▸") {
			t.Errorf("row %d: the cursor scrolled out of view", a.plans.sel)
		}
	}
}

func TestUsageShowsRenewal(t *testing.T) {
	a := &App{usage: parseUsage(t, usageJSON("null"))}
	a.plans.subs = []auth.Subscription{{ID: "1", AutoRenew: true, Renewal: &auth.Renewal{Outlook: auth.RenewalWillRenew}}}
	wantIn(t, a.viewUsage(), "renews in 3d 4h", "resets in 2h 14m")
}

func TestFreeModels(t *testing.T) {
	zero := 0.0
	free := auth.Model{ID: "glm-flash-free", Name: "GLM Flash Free"}
	free.Pricing.InputPrice, free.Pricing.OutputPrice = &zero, &zero

	holder := &App{usage: parseUsage(t, usageJSON("null")), models: []auth.Model{free}}
	if holder.payer(free) != auth.PayerFree || holder.needsPlan(free) {
		t.Error("a plan holder is refused a free model that no plan lists")
	}
	none := &App{usage: parseUsage(t, `{"plans":[],"credit":null}`), models: []auth.Model{free}}
	wantIn(t, none.viewModels(), "free", "needs plan")
}

package tui

import (
	"path/filepath"
	"testing"

	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
)

// modelsApp holds packages with glm-5-4 but not gpt-5-6, the pricier model.
func modelsApp(t *testing.T, credit string) *App {
	t.Helper()
	model := func(id string, price float64) auth.Model {
		m := auth.Model{ID: id, Name: id}
		m.Pricing.InputPrice, m.Pricing.OutputPrice = &price, &price
		return m
	}
	return &App{auth: &auth.Client{}, state: viewLoggedIn, tab: tabModels, sel: tabModels, focus: true, width: 100, height: 24,
		settingsPath: filepath.Join(t.TempDir(), "settings.json"), modelsTried: true,
		usage: parseUsage(t, usageJSON(credit)), credit: &auth.Credit{Balance: 5, Currency: "USD", ExtraUsage: credit != "null"},
		models: []auth.Model{model("glm-5-4", 1), model("gpt-5-6", 9)}}
}

const creditOn = `{"currency":"USD","concurrency":{"current":0,"limit":10}}`

func TestChooseModelOutsidePackages(t *testing.T) {
	a := modelsApp(t, "null")
	wantIn(t, a.View(), "not in package", "in package")
	press(a, "enter")
	if s, err := config.LoadSettings(a.settingsPath); err != nil || s.Model != "gpt-5-6" {
		t.Fatalf("saved %q, %v; want gpt-5-6", s.Model, err)
	}
	wantIn(t, a.viewModels(), "gpt-5-6 is not in your packages", "turn extra usage on?", "once their usage is used up", "$5, with no monthly limit")

	press(a, "enter") // only y confirms
	if a.savingExtra {
		t.Fatal("enter turned extra usage on")
	}
	press(a, "n")
	if a.savingExtra || a.askExtra != nil || a.modelName() != "gpt-5-6" {
		t.Fatalf("n: saving = %v, model = %q", a.savingExtra, a.modelName())
	}
	wantIn(t, a.viewAgents(), "not in package, extra usage is off")

	press(a, "enter", "y")
	if !a.savingExtra {
		t.Fatal("y did not save")
	}
	a.Update(extraUsageMsg{credit: &auth.Credit{Balance: 5, Currency: "USD", ExtraUsage: true}})
	if a.savingExtra || !a.credit.ExtraUsage || !a.refreshing {
		t.Error("the change was not applied and reloaded")
	}
}

func TestChooseModelCreditPays(t *testing.T) {
	a := modelsApp(t, creditOn)
	wantIn(t, a.viewModels(), "uses credit")
	press(a, "enter")
	if a.askExtra != nil || a.noticeErr {
		t.Errorf("asked although credit can pay: %q", a.notice)
	}
	wantIn(t, a.viewAgents(), "uses credit, $5 left")
	a.credit.Balance = 0
	press(a, "enter")
	if !a.noticeErr {
		t.Errorf("no warning about an empty balance: %q", a.notice)
	}
}

func TestDefaultModelPrefersPackage(t *testing.T) {
	if got := modelsApp(t, creditOn).modelName(); got != "glm-5-4" {
		t.Errorf("default = %q, want the package's model rather than one that spends credit", got)
	}
}

func TestExtraUsageSwitch(t *testing.T) {
	a := modelsApp(t, creditOn)
	a.tab, a.sel, a.chosen = tabUsage, tabUsage, "gpt-5-6"
	press(a, "e")
	wantIn(t, a.viewUsage(), "turn extra usage off?", "That includes gpt-5-6")
	wantIn(t, a.View(), "y confirm")
	press(a, "y")
	if !a.savingExtra {
		t.Error("y did not save")
	}

	a = modelsApp(t, "null")
	a.usage.Packages, a.tab, a.sel = nil, tabUsage, tabUsage
	if press(a, "e"); a.askExtra != nil {
		t.Error("offered extra usage without a package, where credit always pays")
	}
}

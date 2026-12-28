package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/zettawlab/aicli/internal/auth"
)

func TestUntil(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Minute, "now"},
		{45 * time.Minute, "45m"},
		{134 * time.Minute, "2h 14m"},
		{76 * time.Hour, "3d 4h"},
	}
	for _, c := range cases {
		if got := until(time.Now().Add(c.d + 20*time.Second)); got != c.want {
			t.Errorf("until(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestUsageBarClamps(t *testing.T) {
	for _, pct := range []float64{-5, 0, 0.1, 50, 100, 150} {
		bar := usageBar(pct, 20)
		if n := strings.Count(bar, "▰") + strings.Count(bar, "▱"); n != 20 {
			t.Errorf("usageBar(%v) has %d slots, want 20", pct, n)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	for n, want := range map[int64]string{950: "950", 12_345: "12.3K", 38_759_066: "38.8M", 2_100_000_000: "2.1B"} {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{7: "7", 999: "999", 24873: "24,873", 1234567: "1,234,567"} {
		if got := formatCount(n); got != want {
			t.Errorf("formatCount(%d) = %q, want %q", n, got, want)
		}
	}
}

// usageJSON is a GET /v1/usage body with two plans: a short one and a long one
// whose usage starts again before it ends.
func usageJSON(credit string) string {
	at := func(d time.Duration) string { return time.Now().Add(d + 20*time.Second).UTC().Format(time.RFC3339) }
	return `{"plans":[
		{"subscription_id":"1","plan":{"id":"claude-lite","name":"Claude Lite","logo_url":null},"used_pct":37.5,"resets_at":null,
		 "ends_at":"` + at(76*time.Hour) + `","concurrency":{"current":2,"limit":10},"allowed_models":["claude-opus-5-6"]},
		{"subscription_id":"2","plan":{"id":"zhipu-pro","name":"Zhipu Pro","logo_url":null},"used_pct":4,
		 "resets_at":"` + at(134*time.Minute) + `","ends_at":"` + at(900*time.Hour) + `","concurrency":{"current":0,"limit":5},"allowed_models":["glm-5-4"]}
	],"credit":` + credit + `,"as_of":"` + at(0) + `"}`
}

func parseUsage(t *testing.T, body string) *auth.Usage {
	t.Helper()
	var u auth.Usage
	if err := json.Unmarshal([]byte(body), &u); err != nil {
		t.Fatal(err)
	}
	return &u
}

func TestViewUsagePlans(t *testing.T) {
	a := &App{usage: parseUsage(t, usageJSON("null")), credit: &auth.Credit{Balance: 5, Currency: "USD"}}
	out := a.viewUsage()
	for _, want := range []string{"Claude Lite", "37.5%", "ends in 3d 4h", "Zhipu Pro", "resets in 2h 14m", "extra usage", "2"} {
		if !strings.Contains(out, want) {
			t.Errorf("usage view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "paying with credit") {
		t.Errorf("a plan holder is shown as paying with credit:\n%s", out)
	}
	if got := a.planName(); got != "Claude Lite +1" {
		t.Errorf("planName = %q", got)
	}
}

func TestViewUsageNoPlan(t *testing.T) {
	a := &App{usage: parseUsage(t, `{"plans":[],"credit":null,"as_of":"2026-12-28T10:00:00Z"}`)}
	if out := a.viewUsage(); !strings.Contains(out, "paying with credit") {
		t.Errorf("usage view without a plan:\n%s", out)
	}
	if got := a.planName(); got != "" {
		t.Errorf("planName = %q, want empty", got)
	}
}

func TestPayer(t *testing.T) {
	credit := `{"currency":"USD","monthly_limit":null,"monthly_spent":null,"resets_at":null,"concurrency":{"current":0,"limit":10}}`
	cases := []struct {
		name  string
		usage *auth.Usage
		model string
		want  auth.Payer
	}{
		{"not loaded", nil, "gpt-5-6", payerUnknown},
		{"no plan", parseUsage(t, `{"plans":[],"credit":null}`), "gpt-5-6", auth.PayerCredit},
		{"in the second plan", parseUsage(t, usageJSON("null")), "glm-5-4", auth.PayerPlan},
		{"in no plan", parseUsage(t, usageJSON("null")), "gpt-5-6", auth.PayerNone},
		{"in no plan, extra usage on", parseUsage(t, usageJSON(credit)), "gpt-5-6", auth.PayerCredit},
		{"in a plan, extra usage on", parseUsage(t, usageJSON(credit)), "glm-5-4", auth.PayerPlan},
	}
	for _, c := range cases {
		if got := (&App{usage: c.usage}).payer(auth.Model{ID: c.model}); got != c.want {
			t.Errorf("%s: payer(%q) = %v, want %v", c.name, c.model, got, c.want)
		}
	}
}

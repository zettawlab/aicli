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

func TestUsageLeft(t *testing.T) {
	for used, want := range map[float64]struct {
		label  string
		filled int
	}{
		-5: {"100% left", 20}, 0: {"100% left", 20}, 37.5: {" 63% left", 13}, 90: {" 10% left", 2},
		99.9: {"  1% left", 1}, 100: {"  0% left", 0}, 150: {"  0% left", 0},
	} {
		bar := leftBar(used, 20)
		if on, off := strings.Count(bar, "▰"), strings.Count(bar, "▱"); on != want.filled || on+off != 20 {
			t.Errorf("leftBar(%v) = %d on, %d off, want %d on of 20", used, on, off, want.filled)
		}
		if got := leftLabel(used); !strings.Contains(got, want.label) {
			t.Errorf("leftLabel(%v) = %q, want %q", used, got, want.label)
		}
	}
}

func TestSelfLimitShowsWhatIsLeft(t *testing.T) {
	limit, spent := 10.0, 4.0
	a := &App{credit: &auth.Credit{Balance: 5, Currency: "USD", MonthlyLimit: &limit},
		usage: &auth.Usage{Credit: &auth.CreditUsage{Currency: "USD", MonthlyLimit: &limit, MonthlySpent: &spent}}}
	wantIn(t, a.viewUsage(), "$10 / month · $6 left")
	spent = 11
	wantIn(t, a.viewUsage(), "$10 / month · $0 left")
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

// usageJSON is a GET /v1/usage body with two packages: a short one and a long one
// whose usage starts again before it ends.
func usageJSON(credit string) string {
	at := func(d time.Duration) string { return time.Now().Add(d + 20*time.Second).UTC().Format(time.RFC3339) }
	return `{"packages":[
		{"subscription_id":"1","package":{"id":"claude-lite","name":"Claude Lite","logo_url":null},"used_pct":37.5,"resets_at":null,
		 "allowances":{"number":1,"total":5,"next_at":"` + at(134*time.Minute) + `"},
		 "ends_at":"` + at(76*time.Hour) + `","concurrency":{"current":2,"limit":10},"allowed_models":["claude-opus-5-6"]},
		{"subscription_id":"2","package":{"id":"zhipu-pro","name":"Zhipu Pro","logo_url":null},"used_pct":4,"allowances":{"number":1,"total":1,"next_at":null},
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

func TestViewUsagePackages(t *testing.T) {
	a := &App{usage: parseUsage(t, usageJSON("null")), credit: &auth.Credit{Balance: 5, Currency: "USD"}}
	out := a.viewUsage()
	for _, want := range []string{"Claude Lite", "63% left", "ends in 3d 4h", "Zhipu Pro", "resets in 2h 14m", "extra usage", "2"} {
		if !strings.Contains(out, want) {
			t.Errorf("usage view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "paying with credit") {
		t.Errorf("a package holder is shown as paying with credit:\n%s", out)
	}
	if got := a.packageName(); got != "Claude Lite +1" {
		t.Errorf("packageName = %q", got)
	}
}

func TestViewUsageNoPackage(t *testing.T) {
	a := &App{usage: parseUsage(t, `{"packages":[],"credit":null,"as_of":"2026-12-28T10:00:00Z"}`)}
	if out := a.viewUsage(); !strings.Contains(out, "paying with credit") {
		t.Errorf("usage view without a package:\n%s", out)
	}
	if got := a.packageName(); got != "" {
		t.Errorf("packageName = %q, want empty", got)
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
		{"no package", parseUsage(t, `{"packages":[],"credit":null}`), "gpt-5-6", auth.PayerCredit},
		{"in the second package", parseUsage(t, usageJSON("null")), "glm-5-4", auth.PayerPackage},
		{"in no package", parseUsage(t, usageJSON("null")), "gpt-5-6", auth.PayerNone},
		{"in no package, extra usage on", parseUsage(t, usageJSON(credit)), "gpt-5-6", auth.PayerCredit},
		{"in a package, extra usage on", parseUsage(t, usageJSON(credit)), "glm-5-4", auth.PayerPackage},
	}
	for _, c := range cases {
		if got := (&App{usage: c.usage}).payer(auth.Model{ID: c.model}); got != c.want {
			t.Errorf("%s: payer(%q) = %v, want %v", c.name, c.model, got, c.want)
		}
	}
}

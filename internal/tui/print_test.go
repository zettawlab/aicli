package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/zettawlab/aicli/internal/auth"
)

func TestPrintUsage(t *testing.T) {
	credit := &auth.Credit{Balance: 12.5, Currency: "USD"}
	wantIn(t, PrintUsage(&auth.Usage{}, credit, nil, nil), "$12.5", "none — paying with credit")

	ends := time.Now().Add(50 * time.Hour)
	u := &auth.Usage{Packages: []auth.PackageUsage{{SubscriptionID: "s1",
		Package: auth.PackageReference{Name: "Apex"}, UsedPct: 39, EndsAt: ends}}}
	subs := []auth.Subscription{{ID: "s1", Renewal: &auth.Renewal{Outlook: auth.RenewalWillRenew}}}
	h := &auth.UsageHistory{Totals: auth.UsageBucket{InputTokens: 1_500_000, OutputTokens: 500_000}}
	wantIn(t, PrintUsage(u, credit, subs, h), "Apex", "61% left", "renews in 2d", "2.0M in the last 30 days", "only your packages pay")
}

func TestPrintPackages(t *testing.T) {
	catalog := []auth.Package{{ID: "p1", Name: "Apex", Price: 20, Currency: "USD", PeriodDays: 30},
		{ID: "p2", Name: "Summit", SoldOut: true}}
	subs := []auth.Subscription{{PackageID: "p1", PackageName: "Apex", EndsAt: time.Now().Add(time.Hour)}}
	out := PrintPackages(catalog, subs)
	wantIn(t, out, "● Apex", "ends in", "Summit", "sold out")
	if strings.Count(out, "Apex") != 1 {
		t.Errorf("a held package is listed twice:\n%s", out)
	}
	wantIn(t, PrintPackages(nil, nil), "no packages")
}

func TestPrintModels(t *testing.T) {
	low, high := 1.0, 5.0
	ms := []auth.Model{{ID: "glm-5-4", ContextWindow: 200_000}, {ID: "claude-opus-5-6"}}
	ms[0].Pricing.InputPrice, ms[1].Pricing.InputPrice = &low, &high
	u := &auth.Usage{Packages: []auth.PackageUsage{{AllowedModels: []string{"glm-5-4"}}}}
	out := PrintModels(ms, u, "glm-5-4")
	wantIn(t, out, "● glm-5-4", "200K", "$1.00", "in package", "not in package")
	if strings.Index(out, "claude-opus-5-6") > strings.Index(out, "glm-5-4") {
		t.Errorf("not sorted priciest first:\n%s", out)
	}
	if out := PrintModels(ms, nil, ""); strings.Contains(out, "package") {
		t.Errorf("payer shown without usage:\n%s", out)
	}
}

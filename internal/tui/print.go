// print.go renders usage, packages and models once, for the commands that print
// them without opening the app. Colors are dropped when stdout is not a
// terminal.
package tui

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"

	"github.com/zettawlab/aicli/internal/auth"
)

// LocalTZ is the time zone to ask for usage history in; "" when unknown.
func LocalTZ() string { return localTZ() }

// PrintUsage is `zettaw usage`: credit, then what is left of each package.
// subs say which packages renew; history may be nil.
func PrintUsage(u *auth.Usage, c *auth.Credit, subs []auth.Subscription, history *auth.UsageHistory) string {
	var b strings.Builder
	kv(&b, "credit", CodeStyle.Render(money(c.Balance, c.Currency)))
	if c.MonthlyLimit != nil {
		limit := money(*c.MonthlyLimit, c.Currency) + " / month"
		if u.Credit != nil && u.Credit.MonthlySpent != nil {
			limit += DimStyle.Render(" · " + money(max(*c.MonthlyLimit-*u.Credit.MonthlySpent, 0), c.Currency) + " left")
		}
		kv(&b, "self-limit", limit)
	}
	if len(u.Packages) > 0 {
		extra := "off" + DimStyle.Render(" — only your packages pay")
		if c.ExtraUsage {
			extra = "on" + DimStyle.Render(" — credit pays for what your packages cannot")
		}
		kv(&b, "extra usage", extra)
	}
	if history != nil {
		kv(&b, "tokens", formatTokens(history.Totals.Tokens())+DimStyle.Render(" in the last 30 days"))
	}
	if len(u.Packages) == 0 {
		kv(&b, "package", DimStyle.Render("none — paying with credit"))
		return b.String()
	}

	held := packagesState{subs: subs}
	nameW := 0
	for i := range u.Packages {
		nameW = max(nameW, runewidth.StringWidth(u.Packages[i].Package.Name))
	}
	b.WriteString("\n")
	for i := range u.Packages {
		p := &u.Packages[i]
		s := held.sub(p.SubscriptionID)
		ends := usageEnds(p, s != nil && s.Renews())
		if resets := resetsLeft(p); resets != "" {
			ends += " · " + resets
		}
		fmt.Fprintf(&b, "  %s %s %s%s\n", CodeStyle.Render(pad(p.Package.Name, nameW)),
			leftBar(p.UsedPct, 20), leftLabel(p.UsedPct), DimStyle.Render("  "+ends))
	}
	return b.String()
}

// PrintPackages is `zettaw packages`: the packages held, then the others on sale.
func PrintPackages(catalog []auth.Package, subs []auth.Subscription) string {
	state := packagesState{catalog: catalog, subs: subs}
	rows := state.rows()
	if len(rows) == 0 {
		return "  " + DimStyle.Render("no packages on sale right now") + "\n"
	}
	table := [][]string{{"package", "price", "length", "resets", "status"}}
	for _, r := range rows {
		status := "on sale"
		if s := packageStatus(r); s != "" {
			status = s
		}
		table = append(table, []string{
			CodeStyle.Render(r.name()), r.price(), fmt.Sprintf("%d days", r.days()),
			fmt.Sprint(r.split().Resets()), status,
		})
	}
	return printTable(table, func(i int) bool { return rows[i].sub != nil })
}

// PrintModels is `zettaw models`: the catalog, priciest first, with the
// selected model marked. usage may be nil; what pays is then left out.
func PrintModels(models []auth.Model, usage *auth.Usage, selected string) string {
	a := &App{usage: usage}
	sorted := auth.SortModels(models)
	table := [][]string{{"model", "context", "input", "output", "paid by"}}
	for _, m := range sorted {
		table = append(table, []string{
			CodeStyle.Render(m.ID), formatCtx(m.ContextWindow),
			priceCell(m.Pricing.InputPrice), priceCell(m.Pricing.OutputPrice), a.payerLabel(m),
		})
	}
	return printTable(table, func(i int) bool { return sorted[i].ID == selected }) +
		"\n  " + DimStyle.Render("USD per 1M tokens · ● runs when you don't pass --model") + "\n"
}

// printTable lines up rows, the first one being the header, and puts a ● before
// the marked ones (counted without the header).
func printTable(rows [][]string, marked func(i int) bool) string {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], escapedWidth(cell))
		}
	}
	var b strings.Builder
	for n, row := range rows {
		marker := "  "
		if n > 0 && marked(n-1) {
			marker = SuccessStyle.Render("● ")
		}
		line := marker
		for i, cell := range row {
			if n == 0 {
				cell = DimStyle.Render(cell)
			}
			line += padStyled(cell, widths[i]) + "  "
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

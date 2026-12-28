// plans_ui.go is the plans tab: the plans the user holds, then the others on
// sale. Enter on a held plan turns auto-renew on or off after a "y"; enter on
// another opens its checkout page in the browser, where it is paid for.
package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/zettawlab/aicli/internal/auth"
)

// plansState is the plans tab. catalog and subs are nil until loaded.
type plansState struct {
	catalog []auth.Plan
	subs    []auth.Subscription
	err     string // last fetch error, "" when fine
	sel     int    // highlighted row
	confirm *autoRenewChange
	saving  bool // an auto-renew change is in flight
}

// autoRenewChange is a change of auto-renew awaiting "y".
type autoRenewChange struct {
	sub auth.Subscription
	on  bool
}

// autoRenewMsg carries the result of an auto-renew change.
type autoRenewMsg struct {
	sub *auth.Subscription
	err error
}

// planRow is one line of the tab: a held plan (sub set; plan nil once it is no
// longer sold), or a plan on sale.
type planRow struct {
	sub  *auth.Subscription
	plan *auth.Plan
}

func (r planRow) name() string {
	if r.sub != nil {
		return r.sub.PlanName
	}
	return r.plan.Name
}

// price is what the current period cost, or what the plan costs to buy.
func (r planRow) price() string {
	if r.sub != nil {
		return money(r.sub.PriceAmount, r.sub.PriceCurrency)
	}
	return money(r.plan.Price, r.plan.Currency)
}

func (r planRow) days() int {
	if r.sub != nil {
		return r.sub.PeriodDays
	}
	return r.plan.PeriodDays
}

// loaded applies a fetch; a failed part keeps the last good data.
func (p *plansState) loaded(catalog []auth.Plan, subs []auth.Subscription, err error) {
	if catalog != nil {
		p.catalog = catalog
	}
	if subs != nil {
		p.subs = subs
	}
	p.err = ""
	if err != nil {
		p.err = err.Error()
	}
	p.sel = max(min(p.sel, len(p.rows())-1), 0)
}

// sub returns the held subscription with this id, or nil.
func (p *plansState) sub(id string) *auth.Subscription {
	for i := range p.subs {
		if p.subs[i].ID == id {
			return &p.subs[i]
		}
	}
	return nil
}

// rows lists the held plans, then the plans on sale the user does not hold.
func (p *plansState) rows() []planRow {
	var rows []planRow
	held := map[string]bool{}
	for i := range p.subs {
		s := &p.subs[i]
		held[s.PlanID] = true
		row := planRow{sub: s}
		if j := slices.IndexFunc(p.catalog, func(c auth.Plan) bool { return c.ID == s.PlanID }); j >= 0 {
			row.plan = &p.catalog[j]
		}
		rows = append(rows, row)
	}
	for i := range p.catalog {
		if !held[p.catalog[i].ID] {
			rows = append(rows, planRow{plan: &p.catalog[i]})
		}
	}
	return rows
}

// plansKey routes a key press on the focused plans tab.
func (a *App) plansKey(key string) (bool, tea.Cmd) {
	p := &a.plans
	if key == "ctrl+c" {
		return false, nil
	}
	if c := p.confirm; c != nil {
		switch key {
		case "y":
			p.confirm = nil
			p.saving = true
			return true, a.setAutoRenewCmd(c.sub.ID, c.on)
		case "n", "esc", "left":
			p.confirm = nil
			return true, a.flash("cancelled — nothing changed", false)
		}
		return true, nil // only y/n while confirming
	}
	rows := p.rows()
	switch key {
	case "up", "k":
		p.sel = max(p.sel-1, 0)
		return true, nil
	case "down", "j":
		p.sel = max(min(p.sel+1, len(rows)-1), 0)
		return true, nil
	case "enter":
		if p.sel >= len(rows) || p.saving {
			return true, nil
		}
		row := rows[p.sel]
		if s := row.sub; s != nil {
			if !s.AutoRenew && s.Renewal != nil && s.Renewal.Outlook == auth.RenewalPlanUnavailable {
				return true, a.flash(s.PlanName+" is no longer sold, so it cannot renew", true)
			}
			p.confirm = &autoRenewChange{sub: *s, on: !s.AutoRenew}
			return true, nil
		}
		if row.plan.SoldOut {
			return true, a.flash(row.plan.Name+" is sold out", true)
		}
		return true, a.openCheckout(row.plan)
	}
	return false, nil
}

// openCheckout opens the plan's checkout page, or copies its link when no
// browser can be opened.
func (a *App) openCheckout(p *auth.Plan) tea.Cmd {
	link := a.auth.CheckoutURL(p.ID)
	if a.cfg.OpenURL == nil || a.cfg.OpenURL(link) != nil {
		return a.copyFlash(link, "checkout link")
	}
	return a.flash("opened the "+p.Name+" checkout in your browser", false)
}

// setAutoRenewCmd saves a confirmed auto-renew change in the background.
func (a *App) setAutoRenewCmd(id string, on bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		sub, err := a.auth.SetAutoRenew(ctx, id, on)
		return autoRenewMsg{sub: sub, err: err}
	}
}

// autoRenewDone applies the result of an auto-renew change. After an error the
// tab reloads: the subscription may have ended meanwhile.
func (a *App) autoRenewDone(m autoRenewMsg) (tea.Model, tea.Cmd) {
	a.plans.saving = false
	if a.state != viewLoggedIn {
		return a, nil
	}
	if errors.Is(m.err, auth.ErrSessionExpired) {
		return a.sessionExpired()
	}
	if m.err != nil {
		a.refreshing = true
		return a, tea.Batch(a.flash(m.err.Error(), true), a.fetchUsageCmd())
	}
	if s := a.plans.sub(m.sub.ID); s != nil {
		*s = *m.sub
	}
	state := "off"
	if m.sub.AutoRenew {
		state = "on"
	}
	return a, a.flash("auto-renew is "+state+" for "+m.sub.PlanName, false)
}

// plansHint is the footer for the focused plans tab.
func (a *App) plansHint() string {
	p := &a.plans
	if p.confirm != nil {
		return "y confirm · n cancel"
	}
	action := ""
	if rows := p.rows(); p.sel < len(rows) {
		switch row := rows[p.sel]; {
		case row.sub != nil && row.sub.AutoRenew:
			action = "enter turn auto-renew off · "
		case row.sub != nil:
			action = "enter turn auto-renew on · "
		case !row.plan.SoldOut:
			action = "enter buy in browser · "
		}
	}
	return "↑ ↓ select · " + action + "r refresh · ← menu"
}

// viewPlans renders the plans tab: one line per plan, then the details of the
// selected one. The list scrolls so that the details stay on screen.
func (a *App) viewPlans() string {
	p := &a.plans
	var b strings.Builder
	b.WriteString(TitleStyle.Render("plans"))
	b.WriteString("\n")
	rows := p.rows()
	if len(rows) == 0 {
		switch {
		case p.err != "":
			b.WriteString(ErrorStyle.Render("couldn't load plans: "+p.err) + "\n")
			b.WriteString(DimStyle.Render("press r to retry"))
		case p.catalog == nil:
			b.WriteString(DimStyle.Render("loading…"))
		default:
			b.WriteString(DimStyle.Render("no plans on sale right now"))
		}
		return b.String()
	}

	details := a.planDetails(rows[p.sel])

	const colPrice, colDays = 9, 8
	colName := len("plan")
	for _, r := range rows {
		colName = max(colName, runewidth.StringWidth(r.name()))
	}
	colName = min(colName, 20)
	// The details may take what the title, header, blank line and a few rows
	// leave. A question is never cut: the user has to see what they agree to.
	const around = 3
	if room := a.paneHeight() - around - listMinRows; p.confirm == nil {
		details = clipLines(details, max(room, 1))
	}
	from, to := listWindow(len(rows), p.sel, a.paneHeight()-around-strings.Count(details, "\n")-1)
	scrolled := ""
	if to-from < len(rows) {
		scrolled = listRange(from, to, len(rows))
	}
	fmt.Fprintf(&b, "    %s %s %s %s\n", DimStyle.Render(pad("plan", colName)),
		DimStyle.Render(pad("price", colPrice)), DimStyle.Render(pad("length", colDays)), DimStyle.Render(scrolled))
	for i := from; i < to; i++ {
		r := rows[i]
		cursor := "  "
		if i == p.sel && a.focus {
			cursor = BannerStyle.Render("▸ ")
		}
		marker, name := DimStyle.Render("○ "), CodeStyle
		if r.sub != nil {
			marker = SuccessStyle.Render("● ")
		} else if r.plan.SoldOut {
			name = DimStyle
		}
		fmt.Fprintf(&b, "%s%s%s %s %s %s\n", cursor, marker,
			name.Render(pad(runewidth.Truncate(r.name(), colName, "…"), colName)),
			pad(r.price(), colPrice), DimStyle.Render(pad(fmt.Sprintf("%d days", r.days()), colDays)),
			planStatus(r))
	}
	b.WriteString("\n" + details)
	return b.String()
}

// planStatus is the last column: when a held plan ends or renews, or whether
// a plan is sold out.
func planStatus(r planRow) string {
	switch {
	case r.sub != nil && r.sub.Renews():
		return SuccessStyle.Render("renews in " + until(r.sub.EndsAt))
	case r.sub != nil:
		return WarnStyle.Render("ends in " + until(r.sub.EndsAt))
	case r.plan.SoldOut:
		return DimStyle.Render("sold out")
	}
	return ""
}

// planDetails describes the selected plan, or asks to confirm an auto-renew
// change.
func (a *App) planDetails(r planRow) string {
	p := &a.plans
	w := a.contentWidth()
	var b strings.Builder
	if c := p.confirm; c != nil {
		b.WriteString("  " + WarnStyle.Render(confirmTitle(c)) + "\n")
		for _, l := range wrapWords(confirmText(c), w-4) {
			b.WriteString("  " + DimStyle.Render(l) + "\n")
		}
		return strings.TrimSuffix(b.String(), "\n")
	}

	if r.sub != nil {
		text, style := renewalText(r.sub)
		if p.saving {
			text, style = "saving…", DimStyle
		}
		kvWrap(&b, "auto-renew", text, w, style)
	}
	if r.plan != nil && r.plan.Description != "" {
		for _, l := range wrapWords(r.plan.Description, w-4) {
			b.WriteString("  " + DimStyle.Render(l) + "\n")
		}
	}
	if models := a.planModels(r); len(models) > 0 {
		kvWrap(&b, "models", strings.Join(models, ", "), w, CodeStyle)
	}
	parallel, features := 0, []string(nil)
	if r.sub != nil {
		parallel = r.sub.ConcurrentRequests
	} else {
		parallel, features = r.plan.Limits.ConcurrentRequests, r.plan.Features
	}
	kv(&b, "parallel", fmt.Sprintf("%d", parallel)+DimStyle.Render(" requests at once"))
	for i, f := range features {
		label := ""
		if i == 0 {
			label = "features"
		}
		kvWrap(&b, label, f, w, DimStyle)
	}
	if p.err != "" {
		b.WriteString("  " + ErrorStyle.Render(runewidth.Truncate("refresh failed: "+p.err, w-4, "…")) + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// planModels are the models a plan pays for. The usage snapshot covers a held
// plan that is no longer sold.
func (a *App) planModels(r planRow) []string {
	if r.plan != nil {
		return r.plan.Limits.AllowedModels
	}
	if a.usage != nil {
		for _, u := range a.usage.Plans {
			if u.SubscriptionID == r.sub.ID {
				return u.AllowedModels
			}
		}
	}
	return nil
}

// renewalText says what happens when a held plan's period is over.
func renewalText(s *auth.Subscription) (string, lipgloss.Style) {
	r := s.Renewal
	if r == nil {
		if s.AutoRenew {
			return "on", SuccessStyle
		}
		return "off", DimStyle
	}
	switch r.Outlook {
	case auth.RenewalWillRenew:
		return "on — credit pays " + money(r.Price, r.Currency) + " when the period is over", SuccessStyle
	case auth.RenewalInsufficientBalance:
		return "on — but credit is " + money(r.Shortfall, r.Currency) + " short, so the plan will end", WarnStyle
	case auth.RenewalPlanUnavailable:
		return "not possible — this plan is no longer sold", WarnStyle
	}
	return "off — the plan ends when the period is over", DimStyle
}

func confirmTitle(c *autoRenewChange) string {
	if c.on {
		return "turn auto-renew on for " + c.sub.PlanName + "?"
	}
	return "turn auto-renew off for " + c.sub.PlanName + "?"
}

// confirmText spells out what a change does to the user's money or plan.
func confirmText(c *autoRenewChange) string {
	s := &c.sub
	if !c.on {
		return "The plan keeps working until its period is over, then it ends."
	}
	price := "the plan's price"
	if s.Renewal != nil {
		price = money(s.Renewal.Price, s.Renewal.Currency)
	}
	text := "Your credit balance is charged " + price + " (the price can change) in " + until(s.EndsAt)
	if s.EndsWhenUsedUp() {
		text += ", or sooner if the included usage is used up, so it can be charged more than once a month"
	}
	text += "."
	if s.Renewal != nil && s.Renewal.Shortfall > 0 {
		text += " Your balance is " + money(s.Renewal.Shortfall, s.Renewal.Currency) +
			" short now: top up before then, or the plan ends."
	}
	return text
}

// kvWrap writes a label/value row whose value wraps under itself.
func kvWrap(b *strings.Builder, label, text string, w int, style lipgloss.Style) {
	for i, l := range wrapWords(text, w-kvLabelW-4) {
		if i > 0 {
			label = ""
		}
		kv(b, label, style.Render(l))
	}
}

// wrapWords breaks plain text into lines of at most w columns.
func wrapWords(s string, w int) []string {
	lines := strings.Split(lipgloss.NewStyle().Width(max(w, 1)).Render(s), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

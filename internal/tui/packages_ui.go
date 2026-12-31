// packages_ui.go is the packages tab: the packages the user holds, then the others on
// sale. Enter on a held package turns auto-renew on or off after a "y"; enter on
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

// packagesState is the packages tab. catalog and subs are nil until loaded.
type packagesState struct {
	catalog []auth.Package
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

// packageRow is one line of the tab: a held package (sub set; pkg nil once it is no
// longer sold), or a package on sale.
type packageRow struct {
	sub *auth.Subscription
	pkg *auth.Package
}

func (r packageRow) name() string {
	if r.sub != nil {
		return r.sub.PackageName
	}
	return r.pkg.Name
}

// price is what the current period cost, or what the package costs to buy.
func (r packageRow) price() string {
	if r.sub != nil {
		return money(r.sub.PriceAmount, r.sub.PriceCurrency)
	}
	return money(r.pkg.Price, r.pkg.Currency)
}

func (r packageRow) split() auth.AllowanceSplit {
	if r.sub != nil {
		return r.sub.AllowanceSplit
	}
	return r.pkg.AllowanceSplit
}

func (r packageRow) days() int {
	if r.sub != nil {
		return r.sub.PeriodDays
	}
	return r.pkg.PeriodDays
}

// loaded applies a fetch; a failed part keeps the last good data.
func (p *packagesState) loaded(catalog []auth.Package, subs []auth.Subscription, err error) {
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
func (p *packagesState) sub(id string) *auth.Subscription {
	for i := range p.subs {
		if p.subs[i].ID == id {
			return &p.subs[i]
		}
	}
	return nil
}

// rows lists the held packages, then the packages on sale the user does not hold.
func (p *packagesState) rows() []packageRow {
	var rows []packageRow
	held := map[string]bool{}
	for i := range p.subs {
		s := &p.subs[i]
		held[s.PackageID] = true
		row := packageRow{sub: s}
		if j := slices.IndexFunc(p.catalog, func(c auth.Package) bool { return c.ID == s.PackageID }); j >= 0 {
			row.pkg = &p.catalog[j]
		}
		rows = append(rows, row)
	}
	for i := range p.catalog {
		if !held[p.catalog[i].ID] {
			rows = append(rows, packageRow{pkg: &p.catalog[i]})
		}
	}
	return rows
}

// packagesKey routes a key press on the focused packages tab.
func (a *App) packagesKey(key string) (bool, tea.Cmd) {
	p := &a.packages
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
			if !s.AutoRenew && s.Renewal != nil && s.Renewal.Outlook == auth.RenewalPackageUnavailable {
				return true, a.flash(s.PackageName+" is no longer sold, so it cannot renew", true)
			}
			p.confirm = &autoRenewChange{sub: *s, on: !s.AutoRenew}
			return true, nil
		}
		if row.pkg.SoldOut {
			return true, a.flash(row.pkg.Name+" is sold out", true)
		}
		return true, a.openCheckout(row.pkg)
	}
	return false, nil
}

// openCheckout opens the package's checkout page, or copies its link when no
// browser can be opened.
func (a *App) openCheckout(p *auth.Package) tea.Cmd {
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
	a.packages.saving = false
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
	if s := a.packages.sub(m.sub.ID); s != nil {
		*s = *m.sub
	}
	state := "off"
	if m.sub.AutoRenew {
		state = "on"
	}
	return a, a.flash("auto-renew is "+state+" for "+m.sub.PackageName, false)
}

// packagesHint is the footer for the focused packages tab.
func (a *App) packagesHint() string {
	p := &a.packages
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
		case !row.pkg.SoldOut:
			action = "enter buy in browser · "
		}
	}
	return "↑ ↓ select · " + action + "r refresh · ← menu"
}

// viewPackages renders the packages tab: one line per package, then the details of the
// selected one. The list scrolls so that the details stay on screen.
func (a *App) viewPackages() string {
	p := &a.packages
	var b strings.Builder
	b.WriteString(TitleStyle.Render("packages"))
	b.WriteString("\n")
	rows := p.rows()
	if len(rows) == 0 {
		switch {
		case p.err != "":
			b.WriteString(ErrorStyle.Render("couldn't load packages: "+p.err) + "\n")
			b.WriteString(DimStyle.Render("press r to retry"))
		case p.catalog == nil:
			b.WriteString(DimStyle.Render("loading…"))
		default:
			b.WriteString(DimStyle.Render("no packages on sale right now"))
		}
		return b.String()
	}

	details := a.packageDetails(rows[p.sel])

	const colPrice, colDays = 9, 8
	colName := len("package")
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
	fmt.Fprintf(&b, "    %s %s %s %s\n", DimStyle.Render(pad("package", colName)),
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
		} else if r.pkg.SoldOut {
			name = DimStyle
		}
		fmt.Fprintf(&b, "%s%s%s %s %s %s\n", cursor, marker,
			name.Render(pad(runewidth.Truncate(r.name(), colName, "…"), colName)),
			pad(r.price(), colPrice), DimStyle.Render(pad(fmt.Sprintf("%d days", r.days()), colDays)),
			packageStatus(r))
	}
	b.WriteString("\n" + details)
	return b.String()
}

// packageStatus is the last column: when a held package ends or renews, or whether
// a package is sold out.
func packageStatus(r packageRow) string {
	switch {
	case r.sub != nil && r.sub.Renews():
		return SuccessStyle.Render("renews in " + until(r.sub.EndsAt))
	case r.sub != nil:
		return WarnStyle.Render("ends in " + until(r.sub.EndsAt))
	case r.pkg.SoldOut:
		return DimStyle.Render("sold out")
	}
	return ""
}

// packageDetails describes the selected package, or asks to confirm an auto-renew
// change.
func (a *App) packageDetails(r packageRow) string {
	p := &a.packages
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
	if r.pkg != nil && r.pkg.Description != "" {
		for _, l := range wrapWords(r.pkg.Description, w-4) {
			b.WriteString("  " + DimStyle.Render(l) + "\n")
		}
	}
	if models := a.packageModels(r); len(models) > 0 {
		kvWrap(&b, "models", strings.Join(models, ", "), w, CodeStyle)
	}
	if text := resetsText(r.split(), r.days()); text != "" {
		kvWrap(&b, "resets", text, w, CodeStyle)
	}
	parallel, features := 0, []string(nil)
	if r.sub != nil {
		parallel = r.sub.ConcurrentRequests
	} else {
		parallel, features = r.pkg.Limits.ConcurrentRequests, r.pkg.Features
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

// packageModels are the models a package pays for. The usage snapshot covers a held
// package that is no longer sold.
func (a *App) packageModels(r packageRow) []string {
	if r.pkg != nil {
		return r.pkg.Limits.AllowedModels
	}
	if a.usage != nil {
		for _, u := range a.usage.Packages {
			if u.SubscriptionID == r.sub.ID {
				return u.AllowedModels
			}
		}
	}
	return nil
}

// resetsText says how often a package's usage starts again; "" when it never
// does.
func resetsText(s auth.AllowanceSplit, days int) string {
	text := ""
	if n := s.Resets(); n > 0 {
		text = fmt.Sprintf("%d — full usage again", n)
		if h := s.RefillHours; h != nil && *h == 1 {
			text += ", every hour at most"
		} else if h != nil {
			text += fmt.Sprintf(", every %d hours at most", *h)
		}
	}
	switch {
	case !auth.IsLong(days):
		return text
	case text == "":
		return "every 30 days"
	}
	return text + "; all again every 30 days"
}

// renewalText says what happens when a held package's period is over.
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
		return "on — but credit is " + money(r.Shortfall, r.Currency) + " short, so the package will end", WarnStyle
	case auth.RenewalPackageUnavailable:
		return "not possible — this package is no longer sold", WarnStyle
	}
	return "off — the package ends when the period is over", DimStyle
}

func confirmTitle(c *autoRenewChange) string {
	if c.on {
		return "turn auto-renew on for " + c.sub.PackageName + "?"
	}
	return "turn auto-renew off for " + c.sub.PackageName + "?"
}

// confirmText spells out what a change does to the user's money or package.
func confirmText(c *autoRenewChange) string {
	s := &c.sub
	if !c.on {
		return "The package keeps working until its period is over, then it ends."
	}
	price := "the package's price"
	if s.Renewal != nil {
		price = money(s.Renewal.Price, s.Renewal.Currency)
	}
	text := "Your credit balance is charged " + price + " (the price can change) in " + until(s.EndsAt)
	if s.EndsWhenUsedUp() {
		used := "the included usage is"
		if s.Resets() > 0 {
			used = "the included usage and its resets are"
		}
		text += ", or as soon as " + used + " used up, so it can be charged again within a day"
	}
	text += "."
	if s.Renewal != nil && s.Renewal.Shortfall > 0 {
		text += " Your balance is " + money(s.Renewal.Shortfall, s.Renewal.Currency) +
			" short now: top up before then, or the package ends."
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

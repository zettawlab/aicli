// credit_ui.go is what credit pays for: choosing a model that no held package
// includes, and the extra usage switch that lets credit pay for it.
package tui

import (
	"context"
	"errors"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
)

// extraUsageMsg carries the result of an extra usage change.
type extraUsageMsg struct {
	credit *auth.Credit
	err    error
}

// holdsPackage reports whether the user is known to hold a package. Extra usage only
// matters then: without a package, credit always pays.
func (a *App) holdsPackage() bool { return a.usage != nil && len(a.usage.Packages) > 0 }

// chooseModel saves m as the model for launched agents. Any model can be
// chosen; when nothing would pay for it, the user is asked to turn on extra
// usage.
func (a *App) chooseModel(m auth.Model) tea.Cmd {
	a.chosen = m.ID
	if a.settingsPath != "" {
		if err := config.SaveSettings(a.settingsPath, config.Settings{Model: a.chosen}); err != nil {
			return a.flash(err.Error(), true)
		}
	}
	set := "model set to " + m.Name
	switch a.payer(m) {
	case auth.PayerNone:
		on := true
		a.askExtra = &on
	case auth.PayerFree:
		if a.needsPackage(m) {
			set += " — free once you have bought a package"
		}
	case auth.PayerCredit:
		if a.credit != nil && a.credit.Balance <= 0 {
			return a.flash(set+" — it uses credit, and your balance is empty", true)
		}
		set += " — it uses credit"
	}
	return a.flash(set, false)
}

// usageKey routes a key press on the focused usage tab.
func (a *App) usageKey(key string) (bool, tea.Cmd) {
	if key != "e" || !a.holdsPackage() || a.credit == nil || a.savingExtra {
		return false, nil
	}
	on := !a.credit.ExtraUsage
	a.askExtra = &on
	return true, nil
}

// extraKey answers the extra usage question.
func (a *App) extraKey(key string) (bool, tea.Cmd) {
	switch on := *a.askExtra; key {
	case "ctrl+c":
		return false, nil
	case "y":
		a.askExtra = nil
		a.savingExtra = true
		return true, a.setExtraUsageCmd(on)
	case "n", "esc", "left":
		a.askExtra = nil
		return true, a.flash("extra usage not changed", false)
	}
	return true, nil // only y/n while asking
}

// setExtraUsageCmd saves a confirmed extra usage change in the background.
func (a *App) setExtraUsageCmd(on bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		credit, err := a.auth.UpdateCreditSettings(ctx, auth.CreditUpdate{ExtraUsage: &on})
		return extraUsageMsg{credit: credit, err: err}
	}
}

// extraUsageDone applies the result, then reloads the usage snapshot: it says
// whether credit can pay.
func (a *App) extraUsageDone(m extraUsageMsg) (tea.Model, tea.Cmd) {
	a.savingExtra = false
	if a.state != viewLoggedIn {
		return a, nil
	}
	if errors.Is(m.err, auth.ErrSessionExpired) {
		return a.sessionExpired()
	}
	if m.err != nil {
		return a, a.flash(m.err.Error(), true)
	}
	a.credit = m.credit
	text := "extra usage is off"
	if m.credit.ExtraUsage {
		text = "extra usage is on"
	}
	a.refreshing = true
	return a, tea.Batch(a.flash(text, false), a.fetchUsageCmd())
}

// viewExtraQuestion asks to confirm an extra usage change, wrapped to w
// columns; "" when nothing is asked.
func (a *App) viewExtraQuestion(w int) string {
	if a.askExtra == nil {
		return ""
	}
	title, text := "turn extra usage off?", "Requests that your packages cannot pay for are refused."
	if *a.askExtra {
		title = "turn extra usage on?"
		text = "Credit then pays for every request your packages cannot: models they do not include, " +
			"and any model once their usage is used up."
		if c := a.credit; c != nil {
			text += " Your balance is " + money(c.Balance, c.Currency)
			switch {
			case c.Balance <= 0:
				text += ", so top up before using it."
			case c.MonthlyLimit != nil:
				text += ", limited to " + money(*c.MonthlyLimit, c.Currency) + " a month."
			default:
				text += ", with no monthly limit."
			}
		}
	}
	if m := a.chosenModel(); m != nil && a.payer(*m) != auth.PayerPackage && a.payer(*m) != auth.PayerFree {
		if *a.askExtra {
			title = m.Name + " is not in your packages — " + title
		} else {
			text += " That includes " + m.Name + ", your chosen model."
		}
	}
	var b strings.Builder
	for _, l := range wrapWords(title, w-4) {
		b.WriteString("  " + WarnStyle.Render(l) + "\n")
	}
	for _, l := range wrapWords(text, w-4) {
		b.WriteString("  " + DimStyle.Render(l) + "\n")
	}
	b.WriteString("\n")
	return b.String()
}

// chosenModel is the catalog entry of the saved model, or nil.
func (a *App) chosenModel() *auth.Model {
	for i := range a.models {
		if a.models[i].ID == a.chosen {
			return &a.models[i]
		}
	}
	return nil
}

// payerLabel is the models list's column for what pays for m.
func (a *App) payerLabel(m auth.Model) string {
	switch a.payer(m) {
	case auth.PayerPackage:
		return SuccessStyle.Render(pad("in package", payerLabelW))
	case auth.PayerCredit:
		return WarnStyle.Render(pad("uses credit", payerLabelW))
	case auth.PayerNone:
		return DimStyle.Render(pad("not in package", payerLabelW))
	case auth.PayerFree:
		if a.needsPackage(m) {
			return DimStyle.Render(pad("needs package", payerLabelW))
		}
		return SuccessStyle.Render(pad("free", payerLabelW))
	}
	return pad("", payerLabelW)
}

// payerLabelW is the width of the widest payerLabel.
const payerLabelW = 14

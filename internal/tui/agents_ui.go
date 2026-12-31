// agents_ui.go is the agents tab: the supported coding agents, and the
// details of the selected one (description, endpoint, model, launch
// readiness). Enter on an installed agent quits the TUI and main launches it
// in this terminal.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/auth"
)

// agentsKey routes a key press on the agents tab.
func (a *App) agentsKey(key string) (bool, tea.Cmd) {
	switch key {
	case "up", "k":
		if a.agentSel > 0 {
			a.agentSel--
		}
		return true, nil
	case "down", "j":
		if a.agentSel < len(agents.All)-1 {
			a.agentSel++
		}
		return true, nil
	case "enter":
		ag := &agents.All[a.agentSel]
		if !ag.Installed() {
			return true, a.flash(ag.Name+" is not installed — "+ag.Install, true)
		}
		if a.chosen != "" && !a.modelsTried {
			return true, a.flash("still checking that "+a.chosen+" is available — try again in a moment", true)
		}
		if a.chosenGone() {
			return true, a.flash(a.chosen+" is no longer available — choose another in the models tab", true)
		}
		// agents with no default the proxy serves can't be launched model-less
		if ag.NeedsModel && a.modelName() == "" {
			return true, a.flash("choose a model first — open the models tab", true)
		}
		// launching hands the terminal to another program: quit, main runs
		// the agent after the TUI tears down
		a.launchAgent = ag.ID
		return true, tea.Quit
	case "c":
		ag := &agents.All[a.agentSel]
		if ag.Installed() {
			return true, nil
		}
		return true, a.copyFlash(ag.Install, "install command")
	}
	return false, nil
}

// viewAgents renders the agents tab: one line per agent, then the details
// of the selected one. It is kept short on purpose: the pane has a fixed
// number of rows, and taller content pushes the top of the box off-screen.
func (a *App) viewAgents() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("agents"))
	b.WriteString("\n")

	colName := 0
	for _, ag := range agents.All {
		colName = max(colName, len(ag.Name))
	}
	for i, ag := range agents.All {
		cursor := "  "
		if i == a.agentSel && a.focus {
			cursor = BannerStyle.Render("▸ ")
		}
		status := WarnStyle.Render("○ not installed")
		name := DimStyle.Render(pad(ag.Name, colName))
		if ag.Installed() {
			status = SuccessStyle.Render("● installed")
			name = CodeStyle.Render(pad(ag.Name, colName))
		}
		fmt.Fprintf(&b, "%s%s  %s\n", cursor, name, status)
	}

	sel := &agents.All[a.agentSel]

	// details of the selected agent
	b.WriteString("\n  " + DimStyle.Render(sel.Description) + "\n")
	if !sel.Installed() {
		kv(&b, "install", CodeStyle.Render(sel.Install))
	}
	// the proxy forwards without translating, so the model must be served
	// on the endpoint this agent talks to
	kv(&b, "endpoint", CodeStyle.Render(sel.Wire))
	model := DimStyle.Render("agent's default")
	if n := a.modelName(); n != "" {
		model = CodeStyle.Render(n)
		payer := payerUnknown
		if m := a.chosenModel(); m != nil {
			payer = a.payer(*m)
		}
		switch {
		case payer == auth.PayerNone:
			model += WarnStyle.Render(" · not in package, extra usage is off")
		case payer == auth.PayerCredit && a.credit != nil:
			model += DimStyle.Render(" · uses credit, " + money(a.credit.Balance, a.credit.Currency) + " left")
		default:
			model += DimStyle.Render(" · change in models")
		}
	} else if a.chosenGone() {
		model = WarnStyle.Render(a.chosen + " is gone — choose in models")
	} else if sel.NeedsModel {
		model = WarnStyle.Render("none — choose in models")
	}
	kv(&b, "model", model)
	proxy := DimStyle.Render("checking…")
	if a.proxy != nil {
		proxy = ErrorStyle.Render("● unreachable")
		if a.proxy.Up {
			proxy = SuccessStyle.Render("● up") + DimStyle.Render(" "+a.auth.ProxyURL())
		}
	}
	kv(&b, "proxy", proxy)
	key := WarnStyle.Render("● missing") + DimStyle.Render(" — created on launch")
	if dk := a.auth.DeviceKey(); dk != nil {
		key = SuccessStyle.Render("● ready") + DimStyle.Render(" "+maskKey(dk.Key))
	}
	kv(&b, "api key", key)
	if badge := a.rtkBadge(sel.ID); badge != "" {
		kv(&b, "rtk", badge)
	}

	b.WriteString("\n" + DimStyle.Render("enter launches "+sel.Name+" in this terminal, routed through zettaw"))
	return b.String()
}

// LaunchSettings is what the chosen agent runs with: the proxy, and the
// model shown in the agents tab (saved choice, else the default) with its
// catalog limits. APIKey is left for the caller to fill.
func (a *App) LaunchSettings() agents.Launch {
	l := agents.Launch{ProxyURL: a.auth.ProxyURL(), Model: a.modelName()}
	for _, m := range a.models {
		if m.ID == l.Model {
			l.ContextWindow = m.ContextWindow
			l.MaxOutputTokens = m.MaxOutputTokens
			break
		}
	}
	return l
}

// LaunchAgent returns the id of the agent the user chose to launch, or ""
// when none; main checks it after the program exits and runs the agent.
func (a *App) LaunchAgent() string {
	return a.launchAgent
}

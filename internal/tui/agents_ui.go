// agents_ui.go is the agents tab: the supported coding agents, whether each
// is installed, and launch readiness (proxy, device key, model). Enter on an
// installed agent quits the TUI and main launches it in this terminal.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/code/internal/agents"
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
	case "e":
		dk := a.auth.DeviceKey()
		if dk == nil {
			return true, a.flash("no api key on this device yet — open the api key tab", true)
		}
		return true, a.copyFlash(a.agentEnv(&agents.All[a.agentSel], dk.Key), "env vars")
	}
	return false, nil
}

// viewAgents renders the agents tab.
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
		fmt.Fprintf(&b, "    %s\n", DimStyle.Render(ag.Description))
		if i == a.agentSel && !ag.Installed() {
			fmt.Fprintf(&b, "    %s %s\n", DimStyle.Render("install:"), CodeStyle.Render(ag.Install))
		}
	}

	// launch readiness, shared by every agent
	b.WriteString("\n  " + TitleStyle.Render("routing") + "\n")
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
	model := DimStyle.Render("agent's default")
	if n := a.modelName(); n != "" {
		model = CodeStyle.Render(n) + DimStyle.Render(" · change in models")
	}
	kv(&b, "model", model)

	// the same settings as shell exports, for running the agent by hand
	sel := &agents.All[a.agentSel]
	shown := "<api key>"
	if dk := a.auth.DeviceKey(); dk != nil {
		shown = maskKey(dk.Key)
	}
	b.WriteString("\n  " + TitleStyle.Render("run "+sel.Name+" by hand") + DimStyle.Render("  e copies with the real key") + "\n")
	for _, line := range strings.Split(a.agentEnv(sel, shown), "\n") {
		b.WriteString("  " + CodeStyle.Render(line) + "\n")
	}

	b.WriteString("\n" + DimStyle.Render("enter launches the agent in this terminal, routed through zettaw"))
	return b.String()
}

// agentEnv is the export block routing ag through the proxy with key and
// the chosen model.
func (a *App) agentEnv(ag *agents.Agent, key string) string {
	var lines []string
	l := a.LaunchSettings()
	l.APIKey = key
	for _, kv := range ag.Env(l) {
		if strings.HasSuffix(kv, "=") {
			continue // blank-outs only matter when launched from here
		}
		lines = append(lines, "export "+kv)
	}
	return strings.Join(lines, "\n")
}

// LaunchSettings is what the chosen agent runs with: the proxy, and the
// model shown in the agents tab (saved choice, else the default) with its
// catalog context window. APIKey is left for the caller to fill.
func (a *App) LaunchSettings() agents.Launch {
	l := agents.Launch{ProxyURL: a.auth.ProxyURL(), Model: a.modelName()}
	for _, m := range a.models {
		if m.ID == l.Model {
			l.ContextWindow = m.ContextWindow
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

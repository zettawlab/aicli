// cache_ui.go is the cache tab: what rtk (Rust Token Killer) has saved when
// it is installed — lifetime tokens saved, an estimate of their value at the
// chosen model's input price, and which agents are wired to use it.
//
// Enter on an agent that isn't set up previews what `rtk init` would change
// (a dry run) and waits for "y" before writing that agent's global config.
package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/rtk"
)

// cacheState holds the last rtk probe.
type cacheState struct {
	prober  *rtk.Prober
	status  *rtk.Status
	loading bool
	sel     int // highlighted agent row
	// plan is a setup preview awaiting "y"; nil when none.
	plan *cachePlan
	// busy describes a running dry run or setup ("" when idle).
	busy string
}

// cachePlan is the previewed rtk setup for one agent.
type cachePlan struct {
	agent   string
	changes []string
}

type (
	cacheStatusMsg struct{ status *rtk.Status }
	cachePlanMsg   struct {
		plan *cachePlan
		err  error
	}
	cacheSetupMsg struct {
		agent string
		err   error
	}
)

func newCacheState() cacheState {
	return cacheState{prober: rtk.New(), loading: true}
}

// cacheStatusCmd probes rtk in the background.
func (a *App) cacheStatusCmd() tea.Cmd {
	p := a.cache.prober
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return cacheStatusMsg{status: p.Status(ctx)}
	}
}

// cacheKey routes a key press on the focused cache tab.
func (a *App) cacheKey(key string) (bool, tea.Cmd) {
	c := &a.cache
	if c.busy != "" {
		switch key {
		case "enter", "y", "n", "c", "r", "up", "down", "k", "j":
			return true, nil // wait for the running rtk command
		}
		return false, nil
	}
	if p := c.plan; p != nil {
		switch key {
		case "y":
			c.plan = nil
			return true, a.cacheSetupCmd(p.agent)
		case "n", "esc", "left":
			c.plan = nil
			return true, a.flash("cancelled — nothing changed", false)
		}
		return true, nil // only y/n while confirming
	}
	switch key {
	case "enter":
		return true, a.cachePlanCmd()
	case "up", "k":
		if c.sel > 0 {
			c.sel--
		}
		return true, nil
	case "down", "j":
		if c.sel < len(agents.All)-1 {
			c.sel++
		}
		return true, nil
	case "r":
		c.loading = true
		return true, a.cacheStatusCmd()
	case "c":
		if !c.status.Installed() {
			return true, a.copyFlash(rtk.Repo, "rtk link")
		}
		if cmd := rtk.SetupCommand(agents.All[c.sel].ID); cmd != "" {
			return true, a.copyFlash(cmd, "setup command")
		}
		return true, nil
	}
	return false, nil
}

// cachePlanCmd previews rtk setup for the highlighted agent; a no-op agent
// (already set up, unsupported) gets a notice instead.
func (a *App) cachePlanCmd() tea.Cmd {
	c := &a.cache
	st := c.status
	if c.loading || !st.Installed() {
		if st != nil && !st.Installed() {
			return a.flash("install rtk first — press c to copy the link", true)
		}
		return nil
	}
	ag := agents.All[c.sel]
	switch st.Hooks[ag.ID] {
	case rtk.HookOn:
		return a.flash("rtk is already set up for "+ag.Name, false)
	case rtk.HookUnsupported:
		return a.flash("rtk has no integration for "+ag.Name, true)
	}
	c.busy = "checking what " + rtk.SetupCommand(ag.ID) + " would change…"
	p, id := c.prober, ag.ID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		changes, err := p.PlanSetup(ctx, id)
		if err != nil {
			return cachePlanMsg{err: err}
		}
		return cachePlanMsg{plan: &cachePlan{agent: id, changes: changes}}
	}
}

// cacheSetupCmd runs the confirmed setup in the background.
func (a *App) cacheSetupCmd(id string) tea.Cmd {
	a.cache.busy = "setting up rtk…"
	p := a.cache.prober
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return cacheSetupMsg{agent: id, err: p.Setup(ctx, id)}
	}
}

// cacheUpdate applies the cache tab's async results.
func (a *App) cacheUpdate(msg tea.Msg) tea.Cmd {
	c := &a.cache
	switch m := msg.(type) {
	case cacheStatusMsg:
		c.status, c.loading = m.status, false
	case cachePlanMsg:
		c.busy = ""
		if errors.Is(m.err, rtk.ErrNothingToChange) {
			// stale status: rtk reports it's set up — refresh the rows
			c.loading = true
			return tea.Batch(a.cacheStatusCmd(), a.flash("rtk is already set up for this agent", false))
		}
		if m.err != nil {
			return a.flash(m.err.Error(), true)
		}
		c.plan = m.plan
	case cacheSetupMsg:
		c.busy = ""
		c.loading = true
		refresh := a.cacheStatusCmd()
		name := m.agent
		if ag := agents.ByID(m.agent); ag != nil {
			name = ag.Name
		}
		if m.err != nil {
			return tea.Batch(refresh, a.flash(m.err.Error(), true))
		}
		return tea.Batch(refresh, a.flash("rtk set up for "+name+" — restart it to apply", false))
	}
	return nil
}

// viewCache renders the cache tab.
func (a *App) viewCache() string {
	c := &a.cache
	var b strings.Builder
	b.WriteString(TitleStyle.Render("cache"))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render("  rtk trims command output before agents read it") + "\n\n")

	st := c.status
	switch {
	case st == nil:
		kv(&b, "rtk", DimStyle.Render("checking…"))
		return b.String()
	case st.Foreign:
		kv(&b, "rtk", ErrorStyle.Render("● different tool on PATH")+DimStyle.Render(" "+st.Path))
		kv(&b, "get rtk", CodeStyle.Render(rtk.Repo))
		return strings.TrimSuffix(b.String(), "\n")
	case !st.Installed():
		kv(&b, "rtk", WarnStyle.Render("○ not installed"))
		kv(&b, "get rtk", CodeStyle.Render(rtk.Repo))
		return strings.TrimSuffix(b.String(), "\n")
	}

	kv(&b, "rtk", SuccessStyle.Render("● installed")+DimStyle.Render(" "+st.Version))
	chartAt := -1 // where the chart goes, once the rest is laid out
	if s := st.Savings; s != nil {
		kv(&b, "saved", CodeStyle.Render(formatTokens(s.SavedTokens)+" tokens")+
			DimStyle.Render(" · "+formatCount(s.Commands)+" commands"))
		if v := a.savedValue(s.SavedTokens); v != "" {
			kv(&b, "worth", v)
		}
		kv(&b, "compression", compressionMeter(s, 24))
		chartAt = b.Len()
	}
	if st.Err != "" {
		kv(&b, "note", WarnStyle.Render(st.Err))
	}

	b.WriteString("\n")
	colName := 0
	for _, ag := range agents.All {
		colName = max(colName, len(ag.Name))
	}
	for i, ag := range agents.All {
		cursor := "  "
		if i == c.sel && a.focus {
			cursor = BannerStyle.Render("▸ ")
		}
		fmt.Fprintf(&b, "%s%s  %s\n", cursor, CodeStyle.Render(pad(ag.Name, colName)), hookLabel(st.Hooks[ag.ID]))
	}
	b.WriteString("\n")
	sel := agents.All[c.sel]
	switch {
	case c.busy != "":
		b.WriteString(BrandSpinner(spinnerFrames[0]) + DimStyle.Render("  "+c.busy))
	case c.plan != nil:
		b.WriteString(WarnStyle.Render("will run ") + CodeStyle.Render(rtk.SetupCommand(c.plan.agent)) + "\n")
		for _, ch := range c.plan.changes {
			b.WriteString(DimStyle.Render("  · "+ch) + "\n")
		}
	case st.Hooks[sel.ID] == rtk.HookOff:
		b.WriteString("  " + CodeStyle.Render("enter") +
			DimStyle.Render(" sets up rtk for "+sel.Name+" · previews first"))
	}
	out := strings.TrimSuffix(b.String(), "\n")
	// the chart only goes in when it fits: a pane taller than the terminal
	// pushes the top of the box off-screen
	if chartAt >= 0 && strings.Count(out, "\n")+1+1+chartHeight <= a.paneHeight() {
		if chart := viewSavingsChart(st.Savings, time.Now(), chartDaysFor(a.contentWidth())); chart != "" {
			out = out[:chartAt] + "\n" + chart + out[chartAt:]
		}
	}
	return out
}

// hookLabel is rtk's integration state for one agent.
func hookLabel(h rtk.HookState) string {
	switch h {
	case rtk.HookOn:
		return SuccessStyle.Render("● using rtk")
	case rtk.HookOff:
		return WarnStyle.Render("○ not set up")
	case rtk.HookUnsupported:
		return DimStyle.Render("not supported by rtk")
	}
	return DimStyle.Render("unknown")
}

// rtkBadge is the short rtk state for the agents tab, "" when rtk is absent.
func (a *App) rtkBadge(id string) string {
	if !a.cache.status.Installed() {
		return ""
	}
	switch a.cache.status.Hooks[id] {
	case rtk.HookOn:
		return SuccessStyle.Render("● on")
	case rtk.HookOff:
		return WarnStyle.Render("○ off") + DimStyle.Render(" · see cache")
	case rtk.HookUnsupported:
		return DimStyle.Render("not supported")
	}
	return ""
}

// savedValue estimates what the saved tokens would have cost as input at
// the chosen model's price. The tokens are tool output the agent would
// otherwise have read, so input pricing is the right rate; it is lifetime
// and machine-wide, hence "≈".
func (a *App) savedValue(tokens int64) string {
	id := a.modelName()
	for _, m := range a.models {
		if m.ID == id && m.Pricing.InputPrice != nil && *m.Pricing.InputPrice > 0 {
			usd := float64(tokens) / 1e6 * *m.Pricing.InputPrice
			return CodeStyle.Render("≈ "+dollar(usd)) + DimStyle.Render(" at "+m.ID+" input price")
		}
	}
	return ""
}

// formatTokens renders a token count compactly: 950, 12.3K, 38.8M.
func formatTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// formatCount adds thousands separators: 24873 → 24,873.
func formatCount(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

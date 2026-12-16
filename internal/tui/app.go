package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
	"github.com/zettawlab/aicli/internal/version"
)

// App is the root Bubble Tea model: a single bordered box holding the
// banner, the option row, and the content for the selected option.
type App struct {
	auth *auth.Client
	cfg  authEnv

	state        viewState
	sel          int  // highlighted option (cursor)
	tab          int  // chosen option whose content is displayed
	focus        bool // true = content pane has keyboard focus (two-level nav)
	err          string
	login        *loginState
	user         *auth.UserInfo
	usage        *auth.Usage
	credit       *auth.Credit
	models       []auth.Model
	history      *auth.UsageHistory // daily usage for the chart; nil until loaded
	modelSel     int                // highlighted model row in the models table
	chosen       string             // selected model name (persisted preference)
	usageErr     string             // last usage/credit fetch error, "" when fine
	modelsErr    string             // last model catalog fetch error
	refreshing   bool               // a dashboard fetch is in flight
	refreshGen   int                // generation of the auto-refresh tick loop
	notice       string             // transient footer notice
	noticeErr    bool
	noticeGen    int
	settingsPath string // where the chosen model persists
	keys         *keysState
	width        int
	height       int
	proxy        *auth.ProxyStatus
	cache        cacheState

	// loginStarted tracks that the user explicitly chose to log in, so the
	// browser only opens on intent, never automatically.
	loginStarted bool
	// agentSel is the highlighted row in the agents tab.
	agentSel int
	// launchAgent is the id of the agent the user chose to launch.
	launchAgent string
	// quitArmed marks the first q/esc: the next q/esc within quitWindow
	// confirms the quit; any other key disarms it.
	quitArmed bool
	// logoutConfirm marks the first enter on logout: a second enter
	// performs it; choosing any other option resets it.
	logoutConfirm bool
}

// authEnv carries what the root model needs beyond the auth client.
type authEnv struct {
	// OpenURL opens a browser/URL handler for the verification link.
	OpenURL func(url string) error
}

type viewState int

const (
	viewLoggedOut viewState = iota
	viewLoginPrompt
	viewPolling
	viewLoggedIn
)

// Tab indexes into tui.TabLabels.
const (
	tabLogin = iota
	tabUsage
	tabModels
	tabKeys
	tabAgents
	tabCache
	tabLogout
	tabQuit
)

// loginState holds the device-code flow data while awaiting approval.
type loginState struct {
	dev     *auth.DeviceAuthResponse
	cancel  context.CancelFunc
	spinner spinnerState
}

type spinnerState struct {
	frame int
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Msg types for async auth work.
type (
	loginStartedMsg struct {
		dev *auth.DeviceAuthResponse
	}
	loginDoneMsg struct {
		user *auth.UserInfo
	}
	errMsg struct {
		err error
	}
	usageLoadedMsg struct {
		user      *auth.UserInfo
		usage     *auth.Usage
		credit    *auth.Credit
		models    []auth.Model
		history   *auth.UsageHistory
		usageErr  error
		modelsErr error
	}
	// usageTickMsg drives the periodic dashboard refresh; gen ties it to
	// the loop that scheduled it so a re-login never runs two loops.
	usageTickMsg    struct{ gen int }
	proxyCheckedMsg struct {
		status auth.ProxyStatus
	}
	logoutDoneMsg struct {
		err error
	}
)

// NewApp builds the root model. Persisted tokens that are unexpired or
// refreshable skip the login flow; the app starts on the dashboard.
func NewApp(a *auth.Client, openURL func(string) error, setPath string) *App {
	app := &App{
		auth:         a,
		cfg:          authEnv{OpenURL: openURL},
		state:        viewLoggedOut,
		sel:          tabLogin,
		tab:          tabLogin,
		settingsPath: setPath,
		cache:        newCacheState(),
	}
	if s, err := config.LoadSettings(setPath); err == nil {
		app.chosen = s.Model
	}
	// an expired access token with a refresh token is still a session: the
	// first API call refreshes it, and a rejected refresh drops to login
	if toks := a.Tokens(); toks != nil && (!toks.Expired() || toks.CanRefresh()) {
		app.state = viewLoggedIn
		app.sel = tabUsage
		app.tab = tabUsage
	}
	return app
}

// loginTimeout bounds the whole device-code flow; device codes typically
// live 5–15 minutes.
const loginTimeout = 10 * time.Minute

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	// rtk is probed up front so the agents tab can show its state
	cmds := []tea.Cmd{a.checkProxyCmd(), a.cacheStatusCmd()}
	if a.state == viewLoggedIn {
		// resumed session: load profile and dashboard data in the background
		cmds = append(cmds, a.fetchUsageCmd(), a.startRefreshLoop())
	}
	return tea.Batch(cmds...)
}

// proxyCheckInterval is how often the proxy status is refreshed.
const proxyCheckInterval = 30 * time.Second

// checkProxyCmd probes the AI proxy endpoint in the background.
func (a *App) checkProxyCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), proxyCheckTimeout)
		defer cancel()
		st := a.auth.CheckProxy(ctx)
		return tea.Batch(
			func() tea.Msg { return proxyCheckedMsg{status: st} },
			tea.Tick(proxyCheckInterval, func(time.Time) tea.Msg {
				return proxyRecheckMsg{}
			}),
		)()
	}
}

// proxyCheckedMsg carries a fresh proxy status; proxyRecheckMsg schedules
// the next periodic probe.
type proxyRecheckMsg struct{}

// proxyCheckTimeout bounds a single probe.
const proxyCheckTimeout = 10 * time.Second

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = m.Width, m.Height
		return a, nil

	case tea.KeyMsg:
		// any key other than q/esc disarms a pending quit confirmation
		if k := m.String(); k != "q" && k != "esc" {
			a.quitArmed = false
		}
		// two-level nav: when the content pane has focus the focused tab
		// owns the keys first; the keys tab handles form/list input
		if a.focus && a.state == viewLoggedIn && a.keys != nil && a.tab == tabKeys {
			if handled, cmd := a.keysKey(m.String()); handled {
				return a, cmd
			}
		}
		// agents tab in focus: cursor + launch
		if a.focus && a.state == viewLoggedIn && a.tab == tabAgents {
			if handled, cmd := a.agentsKey(m.String()); handled {
				return a, cmd
			}
		}
		// cache tab in focus: rtk status, read-only
		if a.focus && a.state == viewLoggedIn && a.tab == tabCache {
			if handled, cmd := a.cacheKey(m.String()); handled {
				return a, cmd
			}
		}
		// models tab in focus: cursor + choose
		if a.focus && a.state == viewLoggedIn && a.tab == tabModels && len(a.models) > 0 {
			switch m.String() {
			case "up", "k":
				if a.modelSel > 0 {
					a.modelSel--
				}
				return a, nil
			case "down", "j":
				if a.modelSel < len(a.models)-1 {
					a.modelSel++
				}
				return a, nil
			case "enter":
				// choose the highlighted model and persist the preference;
				// the cursor indexes the price-sorted rows as rendered
				sorted := sortedModels(a.models)
				if i := a.modelSel; i < len(sorted) {
					if !a.modelAllowed(sorted[i].ID) {
						return a, a.flash(sorted[i].Name+" is not included in your plan", true)
					}
					a.chosen = sorted[i].ID
					if a.settingsPath != "" {
						if err := config.SaveSettings(a.settingsPath, config.Settings{Model: a.chosen}); err != nil {
							return a, a.flash(err.Error(), true)
						}
					}
					return a, a.flash("model set to "+sorted[i].Name, false)
				}
			}
		}
		switch m.String() {
		case "ctrl+c":
			// hard exit bypasses the confirmation: terminal-level interrupt
			if a.login != nil && a.login.cancel != nil {
				a.login.cancel()
			}
			return a, tea.Quit
		case "right", "l", "enter":
			// right (or enter) drills in: opens the highlighted tab and moves
			// keyboard focus to the content pane
			return a, a.onEnter()
		case "left", "esc":
			// left (or esc) backs out: content pane → menu
			if a.state == viewPolling {
				if a.login != nil && a.login.cancel != nil {
					a.login.cancel()
				}
				a.login = nil
				a.state = viewLoginPrompt
				return a, nil
			}
			if a.state == viewLoggedIn && a.focus {
				a.focus = false
				return a, nil
			}
			if m.String() == "esc" && a.state == viewLoggedIn && a.tab != tabUsage {
				a.tab = tabUsage
				a.sel = tabUsage
				return a, nil
			}
			// armed already? second press within the window quits
			if a.quitArmed {
				if a.login != nil && a.login.cancel != nil {
					a.login.cancel()
				}
				return a, tea.Quit
			}
			a.quitArmed = true
			return a, quitArmTimer()
		case "q":
			// armed already? second press within the window quits
			if a.quitArmed {
				if a.login != nil && a.login.cancel != nil {
					a.login.cancel()
				}
				return a, tea.Quit
			}
			a.quitArmed = true
			return a, quitArmTimer()
		case "down", "j":
			a.moveSel(1)
			return a, nil
		case "up", "k":
			a.moveSel(-1)
			return a, nil
		case "r":
			if a.state == viewLoginPrompt && a.err != "" {
				a.err = ""
				return a, a.Login()
			}
			if a.state == viewLoggedIn {
				if a.tab == tabKeys {
					if a.keys == nil {
						a.keys = &keysState{}
					}
					a.keys.loading = true
					return a, a.loadAPIKeyCmd()
				}
				a.refreshing = true
				return a, a.fetchUsageCmd()
			}
		}

	case cacheStatusMsg, cachePlanMsg, cacheSetupMsg:
		return a, a.cacheUpdate(msg)

	case loginStartedMsg:
		a.state = viewPolling
		if a.login != nil {
			a.login.dev = m.dev
		}
		// browser opened from Login() only when the user asked for it
		return a, a.pollCmd(m.dev)

	case loginDoneMsg:
		a.state = viewLoggedIn
		a.user = m.user
		a.tab = tabUsage
		a.sel = tabUsage
		if a.login != nil {
			a.login.cancel = nil
			a.login = nil
		}
		return a, tea.Batch(a.fetchUsageCmd(), a.startRefreshLoop())

	case errMsg:
		if errors.Is(m.err, auth.ErrSessionExpired) {
			return a.sessionExpired()
		}
		if a.state == viewLoggedIn && a.tab == tabKeys && a.keys != nil {
			// surface errors inside the api key tab
			a.keys.err = m.err.Error()
			return a, nil
		}
		if a.state == viewLoggedIn {
			return a, a.flash(m.err.Error(), true)
		}
		a.err = m.err.Error()
		if a.state == viewPolling {
			a.state = viewLoginPrompt
		}
		if a.login != nil {
			a.login = nil
		}
		return a, nil

	case spinnerTickMsg:
		if a.state == viewPolling {
			if a.login != nil {
				a.login.spinner.frame++
			}
			return a, spinnerTick(a.login)
		}

	case usageLoadedMsg:
		a.refreshing = false
		if errors.Is(m.usageErr, auth.ErrSessionExpired) || errors.Is(m.modelsErr, auth.ErrSessionExpired) {
			return a.sessionExpired()
		}
		if m.user != nil {
			a.user = m.user
		}
		// a failed refresh keeps the last good data on screen
		if m.usage != nil {
			a.usage = m.usage
		}
		if m.credit != nil {
			a.credit = m.credit
		}
		if m.history != nil {
			a.history = m.history
		}
		if m.models != nil {
			a.models = m.models
			a.migrateChosen()
		}
		a.usageErr, a.modelsErr = "", ""
		if m.usageErr != nil {
			a.usageErr = m.usageErr.Error()
		}
		if m.modelsErr != nil {
			a.modelsErr = m.modelsErr.Error()
		}
		return a, nil

	case usageTickMsg:
		if m.gen != a.refreshGen || a.state != viewLoggedIn {
			return a, nil // stale loop or logged out: let it die
		}
		next := a.usageTick()
		if a.tab == tabUsage && !a.refreshing {
			a.refreshing = true
			return a, tea.Batch(a.fetchUsageCmd(), next)
		}
		return a, next

	case noticeExpiredMsg:
		if m.gen == a.noticeGen {
			a.notice = ""
		}
		return a, nil

	case quitArmExpiredMsg:
		// window passed without a second press: forget the first one
		a.quitArmed = false
		return a, nil

	case proxyCheckedMsg:
		st := m.status
		a.proxy = &st
		return a, nil

	case proxyRecheckMsg:
		return a, a.checkProxyCmd()

	case apiKeyLoadedMsg:
		if a.keys == nil {
			a.keys = &keysState{}
		}
		a.keys.loading = false
		a.keys.device = m.device
		a.keys.info = m.info
		a.keys.err = ""
		if m.err != nil {
			a.keys.err = m.err.Error()
		}
		return a, nil

	case logoutDoneMsg:
		a.resetSession()
		if m.err != nil {
			return a, a.flash(m.err.Error(), true)
		}
		return a, a.flash("logged out", false)
	}
	return a, nil
}

// sessionExpired handles a rejected refresh token: clear the session and
// show the login screen with the reason.
func (a *App) sessionExpired() (tea.Model, tea.Cmd) {
	a.resetSession()
	a.err = auth.ErrSessionExpired.Error()
	return a, nil
}

// resetSession clears account data and returns to the logged-out view.
func (a *App) resetSession() {
	a.user = nil
	a.usage = nil
	a.credit = nil
	a.history = nil
	a.models = nil
	a.keys = nil
	a.state = viewLoggedOut
	a.logoutConfirm = false
	a.sel = tabLogin
	a.tab = tabLogin
	a.err = ""
	a.usageErr, a.modelsErr = "", ""
	a.refreshGen++ // stop the refresh loop
}

// quitWindow is how long a first q/esc stays armed awaiting confirmation.
const quitWindow = 3 * time.Second

// quitArmExpiredMsg disarms the quit confirmation when the window passes.
type quitArmExpiredMsg struct{}

// quitArmTimer schedules the disarm after quitWindow.
func quitArmTimer() tea.Cmd {
	return tea.Tick(quitWindow, func(time.Time) tea.Msg {
		return quitArmExpiredMsg{}
	})
}

// moveSel moves the highlight cursor across visible options.
func (a *App) moveSel(dir int) {
	n := len(TabLabels)
	for i := 1; i <= n; i++ {
		t := ((a.sel+dir*i)%n + n) % n
		if a.optVisible(t) {
			a.sel = t
			return
		}
	}
}

// optVisible reports whether an option is listed in the current state;
// logout only exists once signed in, quit always does.
func (a *App) optVisible(t int) bool {
	if a.state == viewLoggedIn {
		return true
	}
	return t != tabLogout
}

// quitOptionCmd quits the app from the quit option; the q/esc arm window
// doesn't apply — choosing quit in a list is deliberate.
func (a *App) quitOptionCmd() tea.Cmd {
	if a.login != nil && a.login.cancel != nil {
		a.login.cancel()
	}
	return tea.Quit
}

// onEnter handles the enter key for the current state: choose the
// highlighted option (or start login when logged out).
func (a *App) onEnter() tea.Cmd {
	switch a.state {
	case viewLoggedOut, viewLoginPrompt:
		if a.sel == tabQuit {
			return a.quitOptionCmd()
		}
		if a.sel != tabLogin {
			// browsing other options logged out: point at login instead
			a.err = "log in first — choose login"
			a.sel = tabLogin
			return nil
		}
		a.loginStarted = true
		a.err = ""
		return a.Login()
	case viewPolling:
		return nil
	case viewLoggedIn:
		if a.sel == tabQuit {
			return a.quitOptionCmd()
		}
		if a.sel == tabLogout {
			if a.tab == tabLogout && a.logoutConfirm {
				// confirmed: revoke this device's key, then wipe the session
				a.logoutConfirm = false
				return a.logoutCmd()
			}
			// first enter on logout asks for confirmation
			a.tab = tabLogout
			a.logoutConfirm = true
			return nil
		}
		a.logoutConfirm = false
		a.tab = a.sel
		a.focus = true // enter opens a tab: focus moves to the content pane
		if a.tab == tabKeys {
			// entering the api key tab ensures and loads this device's key
			if a.keys == nil {
				a.keys = &keysState{}
			}
			a.keys.loading = true
			return a.loadAPIKeyCmd()
		}
	}
	return nil
}

// Login kicks off the device-code flow in the background; the browser only
// opens when the user explicitly chose login (loginStarted).
func (a *App) Login() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)
		a.login = &loginState{cancel: cancel}
		dev, err := a.auth.BeginLogin(ctx)
		if err != nil {
			cancel()
			return errMsg{err: err}
		}
		// open the browser here, in the command, on explicit user intent
		if a.loginStarted && a.cfg.OpenURL != nil && dev.VerificationURIComplete != "" {
			_ = a.cfg.OpenURL(dev.VerificationURIComplete)
		}
		return loginStartedMsg{dev: dev}
	}
}

// logoutCmd deletes this device's API key on the server (best-effort: an
// unreachable server still logs out locally), then clears local credentials.
func (a *App) logoutCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), logoutTimeout)
		defer cancel()
		_ = a.auth.RevokeDeviceKey(ctx)
		return logoutDoneMsg{err: a.auth.Logout()}
	}
}

// logoutTimeout bounds the server-side key revocation at logout.
const logoutTimeout = 5 * time.Second

// fetchUsageCmd loads profile, usage windows, credit balance, and model
// pricing in one background call; partial failures degrade to whatever is
// present.
func (a *App) fetchUsageCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		ui, _ := a.auth.UserInfo(ctx)
		usage, usageErr := a.auth.FetchUsage(ctx)
		credit, creditErr := a.auth.FetchCredit(ctx)
		models, modelsErr := a.auth.FetchModels(ctx)
		// the chart is extra: its failure keeps the last series, no error
		history, _ := a.auth.FetchUsageHistory(ctx, localTZ())
		if usageErr == nil {
			usageErr = creditErr
		}
		return usageLoadedMsg{user: ui, usage: usage, credit: credit, models: models,
			history: history, usageErr: usageErr, modelsErr: modelsErr}
	}
}

// usageRefreshInterval is how often the usage tab refreshes while open.
const usageRefreshInterval = 60 * time.Second

// startRefreshLoop begins a new periodic refresh loop, retiring any older
// one (its ticks no longer match refreshGen).
func (a *App) startRefreshLoop() tea.Cmd {
	a.refreshGen++
	return a.usageTick()
}

// usageTick schedules the next tick of the current refresh loop.
func (a *App) usageTick() tea.Cmd {
	gen := a.refreshGen
	return tea.Tick(usageRefreshInterval, func(time.Time) tea.Msg {
		return usageTickMsg{gen: gen}
	})
}

// dashboardTimeout bounds plan/usage/model fetches.
const dashboardTimeout = 15 * time.Second

// pollCmd polls the token endpoint in the background until approval. The
// returned command owns the context; a stores its cancel func so quit/error
// paths can abort the poll.
func (a *App) pollCmd(dev *auth.DeviceAuthResponse) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	if a.login != nil {
		a.login.cancel = cancel
	} else {
		defer cancel()
	}
	return func() tea.Msg {
		defer cancel()
		toks, err := a.auth.PollLogin(ctx, dev)
		if err != nil {
			return errMsg{err: err}
		}
		// every logged-in device holds exactly one API key: create (or
		// replace) it now so agents can launch right away. Without it the
		// CLI is half set up, so the login fails and the tokens are dropped.
		keyCtx, keyCancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer keyCancel()
		if _, err := a.auth.EnsureDeviceKey(keyCtx); err != nil {
			_ = a.auth.Logout()
			return errMsg{err: fmt.Errorf("could not set up this device's API key: %w", err)}
		}
		// fetch profile with the fresh token
		uiCtx, uiCancel := context.WithTimeout(context.Background(), userInfoTimeout)
		defer uiCancel()
		ui, err := a.auth.UserInfo(uiCtx)
		if err != nil {
			// logged in fine; profile fetch is best-effort
			ui = &auth.UserInfo{Name: "signed in"}
		}
		_ = toks
		return loginDoneMsg{user: ui}
	}
}

const userInfoTimeout = 15 * time.Second

// spinnerTick drives the polling spinner.
type spinnerTickMsg struct{}

func spinnerTick(ls *loginState) tea.Cmd {
	if ls == nil {
		return nil
	}
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

// View implements tea.Model: sidebar+content side by side on wide terminals,
// stacked sections on narrow ones.
func (a *App) View() string {
	// columns available inside the border + padding; floored so the box
	// overflows instead of squashing on very narrow terminals
	inner := max(a.width-boxChrome, minInner)

	if a.useSidebar() {
		return a.viewSidebarLayout(inner)
	}

	var b strings.Builder
	// banner section
	b.WriteString(BannerStyle.Render(Banner))
	b.WriteString("\n\n")
	b.WriteString(DimStyle.Render(Tagline + " — "))
	b.WriteString(CodeStyle.Render("zettaw.ai"))
	b.WriteString(DimStyle.Render(" · " + version.Short()))
	b.WriteString("\n")
	// proxy availability line
	b.WriteString(DimStyle.Render("proxy "))
	b.WriteString(LinkStyle.Render(strings.TrimPrefix(a.auth.ProxyURL(), "https://")))
	switch {
	case a.proxy == nil:
		b.WriteString(DimStyle.Render(" · checking…"))
	case a.proxy.Up:
		b.WriteString(SuccessStyle.Render(" ● up"))
		b.WriteString(DimStyle.Render(" " + a.proxy.Latency.Round(time.Millisecond).String()))
	default:
		b.WriteString(ErrorStyle.Render(" ● unreachable"))
	}
	b.WriteString("\n")
	if a.state == viewLoggedIn {
		b.WriteString(DimStyle.Render("signed in as "))
		b.WriteString(CodeStyle.Render(a.userFullName()))
		if a.user != nil && a.user.Email != "" {
			b.WriteString(DimStyle.Render(" · "))
			b.WriteString(DimStyle.Render(a.user.Email))
		}
		if name := a.planName(); name != "" {
			b.WriteString(DimStyle.Render(" · plan "))
			b.WriteString(CodeStyle.Render(name))
		}
		b.WriteString("\n")
	}

	// options section
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(OptionList(a.selForView(), a.tabForView(), a.optVisible))
	b.WriteString("\n")

	// content section
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(a.viewContent())
	b.WriteString("\n")

	// footer: key hints, or the armed quit confirmation
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(a.footerHint())

	return Box.Render(b.String())
}

// contentWidth is the right pane's width in columns (the whole box inner
// width on narrow terminals), for tabs that size graphics to fit.
func (a *App) contentWidth() int {
	inner := max(a.width-boxChrome, minInner)
	if !a.useSidebar() {
		return inner
	}
	// pane column minus the sidebar's border+pad
	return max(inner-boxChrome-sidebarWidth, minContentW)
}

// viewSidebarLayout renders the wide-terminal two-pane view all inside one
// big bordered box: centered heading, divider, panes, divider, footer.
func (a *App) viewSidebarLayout(inner int) string {
	contentW := a.contentWidth()
	h := a.paneHeight()

	right := lipgloss.NewStyle().Width(contentW).Render(wrapLines(a.viewContent(), contentW))
	// a tab with more rows than the pane grows it, so the sidebar keeps its
	// border down to the bottom instead of ending part-way down the content
	if n := strings.Count(right, "\n") + 1; n > h {
		h = n
	}

	left := lipgloss.NewStyle().Height(h).Render(a.viewSidebar())
	left = SidebarPane.Render(left)

	joined := lipgloss.JoinHorizontal(lipgloss.Top, left, right)

	var b strings.Builder
	if a.showHeading() {
		b.WriteString(BannerStyle.Render(Banner))
		b.WriteString("\n\n")
		b.WriteString(DimStyle.Render(Tagline+" — ") + CodeStyle.Render("zettaw.ai") +
			DimStyle.Render(" · "+version.Short()))
		b.WriteString("\n")
		// second header line: chosen model + proxy health
		b.WriteString(a.headerMetaLine(inner))
		b.WriteString("\n")
	}
	// panes section
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(joined)
	b.WriteString("\n")
	// footer
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(a.footerHint())
	return Box.Render(b.String())
}

// headerMetaLine is the header's second line: proxy health on top (left),
// chosen model below it.
func (a *App) headerMetaLine(inner int) string {
	var proxy string
	switch {
	case a.proxy == nil:
		proxy = DimStyle.Render("proxy checking…")
	case a.proxy.Up:
		proxy = DimStyle.Render("proxy ") + SuccessStyle.Render("● up") +
			DimStyle.Render(" "+a.proxy.Latency.Round(time.Millisecond).String())
	default:
		proxy = DimStyle.Render("proxy ") + ErrorStyle.Render("● unreachable")
	}
	var model string
	if n := a.modelName(); n != "" {
		model = DimStyle.Render("model: ") + CodeStyle.Render(n)
	}
	return proxy + "\n" + model
}

// paneMinRows is the smallest usable pane height.
const paneMinRows = 8

// paneHeight is the vertical space the panes get inside the box.
func (a *App) paneHeight() int {
	h := a.height - boxChromeV
	if a.showHeading() {
		// banner(3) + blank + tagline + proxy line + model line + trailing newline
		h -= bannerRows + 2 + 1 + 2
	}
	// dividers: rows for the section separators and footer line
	h -= 4
	if h < paneMinRows {
		return paneMinRows
	}
	return h
}

// showHeading reports whether the heading banner section fits.
func (a *App) showHeading() bool {
	return a.height >= boxChromeV+paneMinRows+bannerRows+6
}

// footerHint is the bottom key-hints line (or armed quit notice).
func (a *App) footerHint() string {
	if a.quitArmed {
		return ErrorStyle.Render("press q again to quit")
	}
	if n := a.noticeLine(); n != "" {
		return n
	}
	if a.state == viewLoggedIn && a.tab == tabKeys && a.focus {
		return DimStyle.Render("s show/hide · c copy key · r refresh · ← menu")
	}
	if a.state == viewLoggedIn && a.tab == tabAgents && a.focus {
		return DimStyle.Render("↑ ↓ select · enter launch · c copy install · ← menu")
	}
	if a.state == viewLoggedIn && a.tab == tabCache && a.focus {
		if a.cache.plan != nil {
			return DimStyle.Render("y apply · n cancel")
		}
		return DimStyle.Render("↑ ↓ select · enter set up · c copy command · r refresh · ← menu")
	}
	if a.state == viewLoggedIn && a.tab == tabModels && a.focus {
		return DimStyle.Render("↑ ↓ select · enter choose · r refresh · ← menu")
	}
	if a.state == viewLoggedIn {
		return DimStyle.Render("↑ ↓ move · → open · ← menu · r refresh · q quit")
	}
	return DimStyle.Render("↑ ↓ move · → open · ← menu · q to quit")
}

// wrapLines hard-wraps each line to w visible columns, keeping ANSI styling.
func wrapLines(s string, w int) string {
	if w <= 0 {
		return s
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		row := ""
		width := 0
		i := 0
		for i < len(line) {
			// skip ANSI escape sequences without counting their width
			if line[i] == '\x1b' {
				j := strings.IndexByte(line[i:], 'm')
				if j < 0 {
					row += line[i:]
					break
				}
				row += line[i : i+j+1]
				i += j + 1
				continue
			}
			r, size := utf8.DecodeRuneInString(line[i:])
			row += string(r)
			width += runewidth.RuneWidth(r)
			if width >= w {
				out = append(out, row)
				row = ""
				width = 0
			}
			i += size
		}
		out = append(out, row)
	}
	return strings.Join(out, "\n")
}

const (
	// boxChrome is what Box consumes horizontally: 2 border columns +
	// 4 padding columns (Padding(0, 2) = 2 each side).
	boxChrome = 6
	// boxChromeV is what Box consumes vertically: 2 border rows.
	boxChromeV = 2
	// minInner is the floor for the content width; below this the banner
	// itself would wrap, so the box overflows rather than squash.
	minInner = 40
	// bannerRows is the banner.txt line count.
	bannerRows = 3
)

// viewContent renders the lower section of the box.
func (a *App) viewContent() string {
	switch a.state {
	case viewLoggedOut, viewLoginPrompt:
		if a.sel == tabQuit {
			return a.viewQuit()
		}
		return a.viewLogin()
	case viewPolling:
		return a.viewPolling()
	case viewLoggedIn:
		return a.viewTab()
	}
	return ""
}

// tabForView shows login as the chosen option while logged out; once signed
// in the stored tab index rules.
func (a *App) tabForView() int {
	if a.state != viewLoggedIn {
		return tabLogin
	}
	return a.tab
}

// selForView pins the cursor to login while polling (state is transitional);
// otherwise the cursor is wherever the user moved it.
func (a *App) selForView() int {
	if a.state == viewPolling {
		return tabLogin
	}
	return a.sel
}

// viewTab renders the content for the active option.
func (a *App) viewTab() string {
	switch a.tab {
	case tabLogin:
		return a.viewAccount()
	case tabUsage:
		return a.viewUsage()
	case tabModels:
		return a.viewModels()
	case tabKeys:
		return a.viewKeys()
	case tabAgents:
		return a.viewAgents()
	case tabCache:
		return a.viewCache()
	case tabLogout:
		return a.viewLogout()
	case tabQuit:
		return a.viewQuit()
	}
	return ""
}

func (a *App) viewLogin() string {
	var b strings.Builder
	if a.err != "" {
		b.WriteString(ErrorStyle.Render("login failed") + ": " + a.err + "\n\n")
		b.WriteString(DimStyle.Render("press ") + CodeStyle.Render("enter") + DimStyle.Render(" to retry"))
		return b.String()
	}
	b.WriteString(TitleStyle.Render("sign in to zettaw.ai"))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render("press ") + CodeStyle.Render("enter") +
		DimStyle.Render(" to start device login (opens your browser)"))
	return b.String()
}

func (a *App) viewPolling() string {
	frame := spinnerFrames[0]
	if a.login != nil {
		frame = spinnerFrames[a.login.spinner.frame%len(spinnerFrames)]
	}
	var b strings.Builder
	b.WriteString(TitleStyle.Render("waiting for you to sign in"))
	b.WriteString("\n\n")
	if a.login != nil && a.login.dev != nil {
		b.WriteString("  open  " + CodeStyle.Render(a.login.dev.VerificationURI) + "\n")
		b.WriteString("  code  " + CodeStyle.Render(a.login.dev.UserCode) + "\n")
	}
	b.WriteString("\n" + BrandSpinner(frame) + DimStyle.Render("  waiting for approval…"))
	return b.String()
}

// viewAccount is the login option once signed in: the user's key details.
func (a *App) viewAccount() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("account"))
	b.WriteString("\n")
	b.WriteString(SuccessStyle.Render("✓ signed in"))
	b.WriteString("\n")

	u := a.user
	if u != nil {
		rows := []struct{ label, value string }{
			{"name", a.userFullName()},
			{"email", u.Email},
			{"username", u.Username},
			{"user id", u.Sub},
		}
		for _, r := range rows {
			if r.value != "" {
				kv(&b, r.label, r.value)
			}
		}
	} else {
		b.WriteString(DimStyle.Render("loading…") + "\n")
	}
	b.WriteString("\n" + DimStyle.Render("tokens are stored in your user config dir"))
	return b.String()
}

// userName picks the best display name from the profile.
func (a *App) userName() string {
	if a.user == nil {
		return ""
	}
	for _, n := range []string{a.user.Name, a.user.PreferredUsername, a.user.Username, a.user.Email} {
		if n != "" {
			return n
		}
	}
	return ""
}

// userFullName prefers "given family" over the display name, e.g.
// "viktor ghorbali" instead of just "Viktor".
func (a *App) userFullName() string {
	if a.user == nil {
		return ""
	}
	full := strings.TrimSpace(a.user.GivenName + " " + a.user.FamilyName)
	if full != "" {
		return full
	}
	return a.userName()
}

// planName returns the subscription plan name from the usage snapshot, or
// "" when the user has no plan (pay-as-you-go credit).
func (a *App) planName() string {
	if a.usage != nil && a.usage.Plan != nil {
		return a.usage.Plan.Name
	}
	return ""
}

func (a *App) viewUsage() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("usage"))
	b.WriteString("\n")
	if a.usage == nil && a.credit == nil {
		if a.usageErr != "" {
			b.WriteString(ErrorStyle.Render("couldn't load usage: "+a.usageErr) + "\n")
			b.WriteString(DimStyle.Render("press r to retry"))
			return b.String()
		}
		b.WriteString(DimStyle.Render("loading…"))
		return b.String()
	}

	// entitlement: subscription plan, or pay-as-you-go credit
	if name := a.planName(); name != "" {
		kv(&b, "plan", CodeStyle.Render(name))
	} else {
		kv(&b, "plan", DimStyle.Render("none — paying with credit"))
	}

	// credit: balance, self-set monthly limit, spillover opt-in
	if c := a.credit; c != nil {
		kv(&b, "credit", CodeStyle.Render(money(c.Balance, c.Currency)))
		if c.MonthlyLimit != nil {
			kv(&b, "self-limit", money(*c.MonthlyLimit, c.Currency)+DimStyle.Render(" / month"))
		}
		if a.usage != nil && a.usage.Plan != nil {
			spill := DimStyle.Render("off — requests stop when a window is full")
			if c.ExtraUsage {
				spill = "on" + DimStyle.Render(" — credit covers usage past the plan")
			}
			kv(&b, "spillover", spill)
		}
	}
	if u := a.usage; u != nil && u.Concurrency != nil && u.Concurrency.Limit != nil {
		kv(&b, "parallel", fmt.Sprintf("%d / %d", u.Concurrency.Current, *u.Concurrency.Limit)+
			DimStyle.Render(" requests in flight"))
	}

	// usage windows: subscribers get rolling, weekly, monthly; credit users
	// none, or one monthly window for their self-set limit
	if a.usage != nil && len(a.usage.Windows) > 0 {
		b.WriteString("\n  " + TitleStyle.Render("windows") + "\n")
		for _, w := range a.usage.Windows {
			line := fmt.Sprintf("  %s %s %s",
				DimStyle.Render(pad(w.Kind, kvLabelW)), usageBar(w.UsedPct, 20), pctStyle(w.UsedPct))
			if w.Used != nil && w.Limit != nil {
				line += "  " + money(*w.Used, w.Currency) + DimStyle.Render(" of ") + money(*w.Limit, w.Currency)
			}
			if !w.ResetsAt.IsZero() {
				line += DimStyle.Render("  resets in " + until(w.ResetsAt))
			}
			b.WriteString(line + "\n")
		}
	} else if a.usage != nil && a.usage.Plan == nil {
		b.WriteString("\n" + DimStyle.Render("no usage windows — spend draws down the credit balance") + "\n")
	}

	// footer: freshness, refresh state, last error (data above is kept)
	b.WriteString("\n")
	chartAt := b.Len() // the chart goes above the footer, if it fits
	switch {
	case a.refreshing:
		b.WriteString(DimStyle.Render("refreshing…"))
	case a.usageErr != "":
		b.WriteString(ErrorStyle.Render("refresh failed: "+a.usageErr) + DimStyle.Render(" · r to retry"))
	case a.usage != nil && !a.usage.AsOf.IsZero():
		b.WriteString(DimStyle.Render("updated " + a.usage.AsOf.Local().Format("15:04") +
			" · refreshes every minute"))
	}
	out := b.String()
	// like the cache chart: only when it fits, a too-tall pane pushes the
	// top of the box off-screen
	if days := chartDaysFor(a.contentWidth()); a.history != nil && days > 0 &&
		strings.Count(out, "\n")+1+chartHeight+1 <= a.paneHeight() {
		now := time.Now()
		chart := viewDailyChart(dailyChart{
			vals:  historySeries(a.history, days, now),
			unit:  "tokens",
			empty: fmt.Sprintf("no requests in the last %d days", days),
		}, now)
		out = out[:chartAt] + chart + "\n" + out[chartAt:]
	}
	return out
}

func (a *App) viewModels() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("models"))
	b.WriteString("\n")
	if len(a.models) == 0 {
		if a.modelsErr != "" {
			b.WriteString(ErrorStyle.Render("couldn't load models: "+a.modelsErr) + "\n")
			b.WriteString(DimStyle.Render("press r to retry"))
			return b.String()
		}
		b.WriteString(DimStyle.Render("loading…"))
		return b.String()
	}

	// rows sorted priciest first; columns: name | context | in | out | bar.
	// Models outside the plan's allowed list are dimmed and can't be chosen.
	sorted := sortedModels(a.models)
	highest := sorted[0].Pricing.InputPrice + sorted[0].Pricing.OutputPrice

	const colCtx, colPrice = 7, 8
	colName := len("model")
	for _, m := range sorted {
		colName = max(colName, runewidth.StringWidth(m.Name))
	}
	colName = min(colName, 28)

	fmt.Fprintf(&b, "      %s %s %s %s\n",
		DimStyle.Render(pad("model", colName)), DimStyle.Render(pad("context", colCtx)),
		DimStyle.Render(pad("input", colPrice)), DimStyle.Render(pad("output", colPrice)))
	for i, m := range sorted {
		allowed := a.modelAllowed(m.ID)
		marker := DimStyle.Render("○ ")
		if m.ID == a.modelName() {
			marker = SuccessStyle.Render("● ")
		}
		cursor := "  "
		if i == a.modelSel && a.focus {
			cursor = BannerStyle.Render("▸ ")
		}
		name := m.Name
		if runewidth.StringWidth(name) > colName {
			name = runewidth.Truncate(name, colName, "…")
		}
		nameCell := CodeStyle.Render(pad(name, colName))
		tail := priceBar(m.Pricing.InputPrice+m.Pricing.OutputPrice, highest)
		if !allowed {
			nameCell = DimStyle.Render(pad(name, colName))
			tail = DimStyle.Render("not in plan")
		}
		fmt.Fprintf(&b, "  %s%s%s %s %s %s %s\n",
			cursor, marker, nameCell,
			DimStyle.Render(pad(formatCtx(m.ContextWindow), colCtx)),
			pad(dollar(m.Pricing.InputPrice), colPrice),
			pad(dollar(m.Pricing.OutputPrice), colPrice),
			tail)
	}
	if a.modelsErr != "" {
		b.WriteString("\n" + ErrorStyle.Render("refresh failed: "+a.modelsErr))
	}
	b.WriteString("\n" + DimStyle.Render("USD per 1M tokens · sorted priciest first · enter to choose"))
	return b.String()
}

// sortedModels returns a copy of ms ordered priciest (input+output) first;
// the models view and its cursor both index this order.
func sortedModels(ms []auth.Model) []auth.Model {
	sorted := make([]auth.Model, len(ms))
	copy(sorted, ms)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Pricing.InputPrice+sorted[i].Pricing.OutputPrice >
			sorted[j].Pricing.InputPrice+sorted[j].Pricing.OutputPrice
	})
	return sorted
}

// modelAllowed reports whether the caller's entitlement permits model id.
// A nil allowed list (or no usage loaded yet) means every model.
func (a *App) modelAllowed(id string) bool {
	if a.usage == nil || a.usage.Limits == nil || a.usage.Limits.AllowedModels == nil {
		return true
	}
	for _, m := range a.usage.Limits.AllowedModels {
		if strings.EqualFold(m, id) {
			return true
		}
	}
	return false
}

// pad left-aligns s into a n-wide plain chunk (visible width only; escape
// sequences are appended after padding by the callers' Render calls).
func pad(s string, n int) string {
	w := runewidth.StringWidth(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}

// escapedWidth measures the visible width of a possibly ANSI-styled string:
// escape sequences are skipped, all other runes counted via runewidth.
func escapedWidth(s string) int {
	w := 0
	i := 0
	for i < len(s) {
		if s[i] == '\x1b' {
			j := strings.IndexByte(s[i:], 'm')
			if j < 0 {
				break
			}
			i += j + 1
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		w += runewidth.RuneWidth(r)
		i += size
	}
	return w
}

// padStyled left-aligns a styled cell to n visible columns, padding after
// the trailing style reset so the next column starts on the grid.
func padStyled(s string, n int) string {
	w := escapedWidth(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}

// migrateChosen rewrites a saved choice stored as a display name (older
// CLI versions) to the model id the proxy expects, and persists it.
func (a *App) migrateChosen() {
	if a.chosen == "" {
		return
	}
	for _, m := range a.models {
		if m.ID == a.chosen {
			return
		}
	}
	for _, m := range a.models {
		if m.Name == a.chosen && m.ID != "" {
			a.chosen = m.ID
			if a.settingsPath != "" {
				_ = config.SaveSettings(a.settingsPath, config.Settings{Model: a.chosen})
			}
			return
		}
	}
}

// modelName returns the effective model: saved choice, else the priciest
// model the plan allows once models are loaded, else empty.
func (a *App) modelName() string {
	if a.chosen != "" {
		return a.chosen
	}
	for _, m := range sortedModels(a.models) {
		if a.modelAllowed(m.ID) {
			return m.ID
		}
	}
	return ""
}

// dollar is a price amount with cents; zero renders as "free".
func dollar(n float64) string {
	if n <= 0 {
		return "free"
	}
	return fmt.Sprintf("$%.2f", n)
}

// priceBar renders a 10-slot bar scaled to max: filled slots as brand
// cyan ▰, empty slots as dim ▱ — same height class, distinct by color and
// glyph, so it reads correctly even where color is stripped.
func priceBar(price, maxP float64) string {
	const slots = 10
	if price <= 0 || maxP <= 0 {
		return DimStyle.Render(strings.Repeat("▱", slots))
	}
	frac := price / maxP
	filled := int(frac*slots + 0.5)
	if filled < 1 {
		filled = 1
	}
	if filled > slots {
		filled = slots
	}
	return BannerStyle.Render(strings.Repeat("▰", filled)) +
		DimStyle.Render(strings.Repeat("▱", slots-filled))
}

// formatCtx shortens a context window to human units.
func formatCtx(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%dK", n/1000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// viewLogout is the logout option: confirmation before wiping the session.
func (a *App) viewLogout() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("logout"))
	b.WriteString("\n")
	if a.logoutConfirm {
		b.WriteString(ErrorStyle.Render("log out of zettaw?"))
		b.WriteString("\n")
		b.WriteString(DimStyle.Render("press ") + CodeStyle.Render("enter") +
			DimStyle.Render(" to confirm · any other option cancels"))
	} else {
		b.WriteString(DimStyle.Render("press ") + CodeStyle.Render("enter") +
			DimStyle.Render(" to log out (you will need to sign in again)"))
	}
	return b.String()
}

// viewQuit is the quit option: exit the app (session is kept).
func (a *App) viewQuit() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("quit"))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render("press ") + CodeStyle.Render("enter") +
		DimStyle.Render(" to exit zettaw"))
	if a.state == viewLoggedIn {
		b.WriteString("\n")
		b.WriteString(DimStyle.Render("your session is kept — next run resumes instantly"))
	}
	return b.String()
}

// money formats an amount with a $ sign; non-USD currencies get a code
// suffix.
func money(n float64, currency string) string {
	s := "$" + formatNum(n)
	if currency != "" && currency != "USD" {
		s += " " + currency
	}
	return s
}

// formatReset renders a window reset instant: rolling windows are intra-day
// so they show a clock time, calendar windows just the date.
func formatReset(kind string, t time.Time) string {
	if kind == "rolling" {
		return t.Format("Jan 2 15:04")
	}
	return t.Format("Jan 2")
}

// formatNum trims trailing zeros from a credit amount.
func formatNum(n float64) string {
	s := fmt.Sprintf("%.2f", n)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

// BrandSpinner styles a spinner frame in brand color.
func BrandSpinner(frame string) string {
	return BannerStyle.Render(frame)
}

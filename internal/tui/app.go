package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/zettawlab/code/internal/auth"
	"github.com/zettawlab/code/internal/config"
	"github.com/zettawlab/code/internal/version"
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
	modelSel     int    // highlighted model row in the models table
	chosen       string // selected model name (persisted preference)
	modelMsg     string // transient feedback after choosing a model
	settingsPath string // where the chosen model persists
	keys         *keysState
	width        int
	height       int
	proxy        *auth.ProxyStatus

	// loginStarted tracks that the user explicitly chose to log in, so the
	// browser only opens on intent, never automatically.
	loginStarted bool
	// launchPending is set when the user asked to launch claude.
	launchPending bool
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
	tabLaunch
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

// keysState is the api-keys tab: loaded keys, button cursor, the highlighted
// list row, the expiry option cursor, and the create form/confirmation UI.
type keysState struct {
	keys []auth.ApiKey
	err  string

	btn     int // 0 create, 1 delete, 2+ = list row r-2
	lastKey int // most recent list row the cursor visited, -1 = none

	// create form
	creating   bool
	step       int // stepName/1/2; 3 = done, showing raw key
	input      string
	keyName    string
	expiryIdx  int // focused expiry option
	created    *auth.CreatedKey
	createBusy bool

	deleteConfirm int // index of a key awaiting a second enter; -1 = none
}

// createExpiries are the choices offered at the expiry step.
var createExpiries = []string{"7", "30", "90", "365"}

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
		user   *auth.UserInfo
		usage  *auth.Usage
		credit *auth.Credit
		models []auth.Model
	}
	proxyCheckedMsg struct {
		status auth.ProxyStatus
	}
	keysLoadedMsg struct {
		keys []auth.ApiKey
	}
	keyCreatedMsg struct {
		created *auth.CreatedKey
	}
	keyDeletedMsg struct {
		id string
	}
)

// NewApp builds the root model. Persisted, unexpired tokens skip the login
// flow; the app starts on the dashboard.
func NewApp(a *auth.Client, openURL func(string) error, setPath string) *App {
	app := &App{
		auth:         a,
		cfg:          authEnv{OpenURL: openURL},
		state:        viewLoggedOut,
		sel:          tabLogin,
		tab:          tabLogin,
		settingsPath: setPath,
	}
	if s, err := config.LoadSettings(setPath); err == nil {
		app.chosen = s.Model
	}
	if toks := a.Tokens(); toks != nil && !toks.Expired() {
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
	cmds := []tea.Cmd{a.checkProxyCmd()}
	if a.state == viewLoggedIn {
		// resumed session: load profile and dashboard data in the background
		cmds = append(cmds, a.fetchUsageCmd())
	}
	return tea.Batch(cmds...)
}

// fetchKeysCmd loads the user's API keys in the background.
func (a *App) fetchKeysCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		keys, err := a.auth.FetchKeys(ctx)
		if err != nil {
			return errMsg{err: err}
		}
		return keysLoadedMsg{keys: keys}
	}
}

// createKeyCmd submits the create form in the background.
func (a *App) createKeyCmd(name string, expiresAt time.Time) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		created, err := a.auth.CreateKey(ctx, auth.CreateKey{Name: name, ExpiresAt: expiresAt})
		if err != nil {
			return errMsg{err: err}
		}
		return keyCreatedMsg{created: created}
	}
}

// deleteKeyCmd deletes the key by ID in the background.
func (a *App) deleteKeyCmd(id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		if err := a.auth.DeleteKey(ctx, id); err != nil {
			return errMsg{err: err}
		}
		return keyDeletedMsg{id: id}
	}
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
		// models tab in focus: cursor + choose
		if a.focus && a.state == viewLoggedIn && a.tab == tabModels && len(a.models) > 0 {
			switch m.String() {
			case "up", "k":
				if a.modelSel > 0 {
					a.modelSel--
				}
				a.modelMsg = ""
				return a, nil
			case "down", "j":
				if a.modelSel < len(a.models)-1 {
					a.modelSel++
				}
				a.modelMsg = ""
				return a, nil
			case "enter":
				// choose the highlighted model and persist the preference;
				// the cursor indexes the price-sorted rows as rendered
				sorted := make([]auth.Model, len(a.models))
				copy(sorted, a.models)
				sort.SliceStable(sorted, func(i, j int) bool {
					return sorted[i].Pricing.InputPrice+sorted[i].Pricing.OutputPrice >
						sorted[j].Pricing.InputPrice+sorted[j].Pricing.OutputPrice
				})
				if i := a.modelSel; i < len(sorted) {
					a.chosen = sorted[i].Name
					if a.settingsPath != "" {
						_ = config.SaveSettings(a.settingsPath, config.Settings{Model: a.chosen})
					}
					a.modelMsg = "✓ model set to " + sorted[i].Name
					return a, nil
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
		}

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
		return a, a.fetchUsageCmd()

	case errMsg:
		if a.state == viewLoggedIn && a.tab == tabKeys && a.keys != nil {
			// surface fetch/create/delete errors inside the keys tab
			a.keys.err = m.err.Error()
			a.keys.createBusy = false
			return a, nil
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
		if m.user != nil {
			a.user = m.user
		}
		a.usage = m.usage
		a.credit = m.credit
		a.models = m.models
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

	case keysLoadedMsg:
		if a.keys == nil {
			a.keys = &keysState{deleteConfirm: -1, lastKey: -1}
		}
		a.keys.keys = m.keys
		a.keys.err = ""
		// keep the cursor inside the shrunken list
		maxRow := 1 + len(m.keys)
		if a.keys.btn > maxRow {
			a.keys.btn = maxRow
		}
		return a, nil

	case keyCreatedMsg:
		if a.keys != nil {
			a.keys.createBusy = false
			a.keys.created = m.created
			a.keys.step = 3 // show the one-time raw key
		}
		return a, a.fetchKeysCmd()

	case keyDeletedMsg:
		if a.keys != nil {
			a.keys.deleteConfirm = -1
		}
		return a, a.fetchKeysCmd()
	}
	return a, nil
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
				// confirmed: wipe the session
				if err := a.auth.Logout(); err != nil {
					a.err = err.Error()
				}
				a.user = nil
				a.usage = nil
				a.credit = nil
				a.models = nil
				a.keys = nil
				a.state = viewLoggedOut
				a.logoutConfirm = false
				a.sel = tabLogin
				a.tab = tabLogin
				return nil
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
			// entering the keys tab (re)loads the list
			if a.keys == nil {
				a.keys = &keysState{deleteConfirm: -1, lastKey: -1}
			}
			return a.fetchKeysCmd()
		}
		if a.tab == tabLaunch {
			// Launching claude hands the terminal to another TUI: quit, main
			// runs the launcher after teardown.
			a.launchPending = true
			return tea.Quit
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

// fetchUsageCmd loads profile, usage windows, credit balance, and model
// pricing in one background call; partial failures degrade to whatever is
// present.
func (a *App) fetchUsageCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		ui, _ := a.auth.UserInfo(ctx)
		usage, _ := a.auth.FetchUsage(ctx)
		credit, _ := a.auth.FetchCredit(ctx)
		models, _ := a.auth.FetchModels(ctx)
		return usageLoadedMsg{user: ui, usage: usage, credit: credit, models: models}
	}
}

// dashboardTimeout bounds plan/usage/model fetches.
const dashboardTimeout = 15 * time.Second

// LaunchPending reports whether the user asked to launch claude; main checks
// it after the program exits and runs the launcher then.
func (a *App) LaunchPending() bool {
	return a.launchPending
}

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
	b.WriteString(DimStyle.Render(" · v" + version.Version))
	b.WriteString("\n")
	// proxy availability line
	b.WriteString(DimStyle.Render("proxy "))
	b.WriteString(LinkStyle.Render("ai.zettaw.com"))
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

// viewSidebarLayout renders the wide-terminal two-pane view all inside one
// big bordered box: centered heading, divider, panes, divider, footer.
func (a *App) viewSidebarLayout(inner int) string {
	contentW := inner - boxChrome - sidebarWidth // pane column minus the sidebar's border+pad
	if contentW < minContentW {
		contentW = minContentW
	}
	h := a.paneHeight()

	left := lipgloss.NewStyle().Height(h).Render(a.viewSidebar())
	left = SidebarPane.Render(left)

	right := lipgloss.NewStyle().Width(contentW).Render(wrapLines(a.viewContent(), contentW))

	joined := lipgloss.JoinHorizontal(lipgloss.Top, left, right)

	var b strings.Builder
	if a.showHeading() {
		b.WriteString(BannerStyle.Render(Banner))
		b.WriteString("\n\n")
		b.WriteString(DimStyle.Render(Tagline+" — ") + CodeStyle.Render("zettaw.ai") +
			DimStyle.Render(" · v"+version.Version))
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
	if a.state == viewLoggedIn && a.tab == tabKeys && a.focus {
		return DimStyle.Render("↑ ↓ select · n create · enter delete · r refresh · ← back to menu")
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
	case tabLaunch:
		return a.viewLaunch()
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
			{"full name", a.userFullName()},
			{"user id", u.Sub},
			{"email", u.Email},
			{"username", u.Username},
		}
		for _, r := range rows {
			if r.value != "" {
				fmt.Fprintf(&b, "  %-16s %s\n", r.label, DimStyle.Render(r.value))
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
		b.WriteString(DimStyle.Render("loading…"))
		return b.String()
	}

	// entitlement: subscription plan, or pay-as-you-go credit
	if name := a.planName(); name != "" {
		b.WriteString("  plan           " + CodeStyle.Render(name) + "\n")
	} else {
		b.WriteString("  plan           " + DimStyle.Render("none — paying with credit") + "\n")
	}

	// credit: balance, self-set monthly limit, spillover opt-in
	if c := a.credit; c != nil {
		b.WriteString("  credit         " + CodeStyle.Render(money(c.Balance, c.Currency)))
		if c.MonthlyLimit != nil {
			b.WriteString(DimStyle.Render("  self-limit " + money(*c.MonthlyLimit, c.Currency) + "/mo"))
		}
		if c.ExtraUsage {
			b.WriteString(DimStyle.Render("  spillover on"))
		}
		b.WriteString("\n")
	}
	if a.usage != nil && a.usage.TotalSpend != nil {
		b.WriteString("  spent          " +
			DimStyle.Render(money(*a.usage.TotalSpend, "USD")+" this period") + "\n")
	}

	// plan usage windows: rolling, weekly, monthly (credit users usually
	// have none — their spend draws down the credit balance)
	if a.usage != nil && len(a.usage.Windows) > 0 {
		b.WriteString("\n  " + TitleStyle.Render("usage windows") + "\n")
		for _, w := range a.usage.Windows {
			line := fmt.Sprintf("  %-9s %s  %s / %s",
				w.Kind, priceBar(w.Used, w.Limit),
				money(w.Used, w.Currency), money(w.Limit, w.Currency))
			if !w.ResetsAt.IsZero() {
				line += DimStyle.Render("  resets " + formatReset(w.Kind, w.ResetsAt))
			}
			b.WriteString(line + "\n")
		}
	} else if a.usage != nil && a.usage.Plan == nil {
		b.WriteString("\n" + DimStyle.Render("no plan windows — spend draws down the credit balance"))
	}
	return b.String()
}

func (a *App) viewModels() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("models"))
	b.WriteString("\n")
	if len(a.models) == 0 {
		b.WriteString(DimStyle.Render("loading…"))
		return b.String()
	}

	// one bar per model, in+out total pricing; rows sorted priciest first.
	// Column layout:  name | context | bar | amount, with a header row and
	// a light rule under it so rows read as a real table.
	sorted := make([]auth.Model, len(a.models))
	copy(sorted, a.models)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Pricing.InputPrice+sorted[i].Pricing.OutputPrice >
			sorted[j].Pricing.InputPrice+sorted[j].Pricing.OutputPrice
	})
	highest := sorted[0].Pricing.InputPrice + sorted[0].Pricing.OutputPrice

	// name column widens to the longest displayed name, clamped so names
	// longer than maxName get truncated (keeps table columns aligned)
	const colCtx = 8
	maxName := len("model")
	for _, m := range sorted {
		if w := runewidth.StringWidth(m.Name); w > maxName {
			// the cursor+marker sit before the name: 4 chars
			maxName = w + 4
		}
	}
	if maxName > 42 {
		maxName = 42 // cap: longest practical name before the pane scrolls
	}
	colName := maxName
	fmt.Fprintf(&b, "  %s│%s│%s\n",
		DimStyle.Render(pad("model", colName)), DimStyle.Render(pad("context", colCtx)),
		DimStyle.Render("price / 1M tokens"))
	for i, m := range sorted {
		total := m.Pricing.InputPrice + m.Pricing.OutputPrice
		// default pick (no saved choice): the priciest row
		isChosen := m.Name == a.chosen || (a.chosen == "" && i == 0)
		marker := "○ "
		if isChosen {
			marker = SuccessStyle.Render("● ")
		}
		cursor := "  "
		if i == a.modelSel {
			cursor = "▸ "
		}
		// truncate over-long names to fit the column
		name := m.Name
		if w := runewidth.StringWidth(name); w > colName-4 {
			name = runewidth.Truncate(name, colName-5, "…")
		}
		fmt.Fprintf(&b, "  %s%s│%s│%s %s\n",
			cursor, marker+CodeStyle.Render(pad(name, colName-4)),
			DimStyle.Render(pad(formatCtx(m.ContextWindow), colCtx)),
			priceBar(total, highest), dollar(total))
	}
	if a.modelMsg != "" {
		b.WriteString("\n" + SuccessStyle.Render(a.modelMsg))
	}
	b.WriteString("\n" + DimStyle.Render("in+out total, USD per 1M tokens · sorted priciest first · enter to choose"))
	return b.String()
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

// modelName returns the effective model: saved choice, else the priciest
// catalog row once models are loaded, else empty.
func (a *App) modelName() string {
	if a.chosen != "" {
		return a.chosen
	}
	if len(a.models) > 0 {
		sorted := make([]auth.Model, len(a.models))
		copy(sorted, a.models)
		sort.SliceStable(sorted, func(i, j int) bool {
			return sorted[i].Pricing.InputPrice+sorted[i].Pricing.OutputPrice >
				sorted[j].Pricing.InputPrice+sorted[j].Pricing.OutputPrice
		})
		return sorted[0].Name
	}
	return ""
}

// maxTotalPrice is the highest in+out total in the catalog.
func maxTotalPrice(ms []auth.Model) float64 {
	mx := 0.0
	for _, m := range ms {
		if t := m.Pricing.InputPrice + m.Pricing.OutputPrice; t > mx {
			mx = t
		}
	}
	return mx
}

// dollar is a fixed-width price amount.
func dollar(n float64) string {
	return fmt.Sprintf("$%-5.2f", n)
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

func (a *App) viewLaunch() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("launch claude"))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render("press ") + CodeStyle.Render("enter") +
		DimStyle.Render(" to start claude through zettaw") + "\n\n")
	b.WriteString(DimStyle.Render("zettaw will hand this terminal to the claude CLI"))
	b.WriteString("\n")
	b.WriteString(DimStyle.Render("with your zettaw credentials already configured"))
	return b.String()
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

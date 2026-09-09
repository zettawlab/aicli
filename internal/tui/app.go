package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/code/internal/auth"
	"github.com/zettawlab/code/internal/version"
)

// App is the root Bubble Tea model: a single bordered box holding the
// banner, the option row, and the content for the selected option.
type App struct {
	auth *auth.Client
	cfg  authEnv

	state  viewState
	sel    int // highlighted option (cursor)
	tab    int // chosen option whose content is displayed
	err    string
	login  *loginState
	user   *auth.UserInfo
	plan   *auth.Plan
	usage  *auth.Usage
	models []auth.Model
	width  int
	height int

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
		plan   *auth.Plan
		usage  *auth.Usage
		models []auth.Model
	}
)

// NewApp builds the root model. Persisted, unexpired tokens skip the login
// flow; the app starts on the dashboard.
func NewApp(a *auth.Client, openURL func(string) error) *App {
	app := &App{
		auth:  a,
		cfg:   authEnv{OpenURL: openURL},
		state: viewLoggedOut,
		sel:   tabLogin,
		tab:   tabLogin,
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
	if a.state == viewLoggedIn {
		// resumed session: load profile and dashboard data in the background
		return a.fetchUsageCmd()
	}
	return nil
}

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
		switch m.String() {
		case "ctrl+c":
			// hard exit bypasses the confirmation: terminal-level interrupt
			if a.login != nil && a.login.cancel != nil {
				a.login.cancel()
			}
			return a, tea.Quit
		case "q", "esc":
			// esc has non-quit meanings first (abort login / back to
			// dashboard); q always goes to quit confirmation.
			if m.String() == "esc" {
				if a.state == viewPolling {
					if a.login != nil && a.login.cancel != nil {
						a.login.cancel()
					}
					a.login = nil
					a.state = viewLoginPrompt
					return a, nil
				}
				if a.state == viewLoggedIn && a.tab != tabUsage {
					a.tab = tabUsage
					a.sel = tabUsage
					return a, nil
				}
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
		case "tab", "down", "j", "right", "l":
			a.moveSel(1)
			return a, nil
		case "shift+tab", "up", "k", "left", "h":
			a.moveSel(-1)
			return a, nil
		case "enter":
			return a, a.onEnter()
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
		a.plan = m.plan
		a.usage = m.usage
		a.models = m.models
		return a, nil

	case quitArmExpiredMsg:
		// window passed without a second press: forget the first one
		a.quitArmed = false
		return a, nil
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
				a.plan = nil
				a.usage = nil
				a.models = nil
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

// fetchUsageCmd loads profile, plan, usage, and model pricing in one
// background call; partial failures degrade to whatever is present.
func (a *App) fetchUsageCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		ui, _ := a.auth.UserInfo(ctx)
		plan, _ := a.auth.FetchPlan(ctx)
		usage, _ := a.auth.FetchUsage(ctx)
		models, _ := a.auth.FetchModels(ctx)
		return usageLoadedMsg{user: ui, plan: plan, usage: usage, models: models}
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

// View implements tea.Model: one box, sections stacked inside.
func (a *App) View() string {
	// columns available inside the border + padding; floored so the box
	// overflows instead of squashing on very narrow terminals
	inner := max(a.width-boxChrome, minInner)

	var b strings.Builder
	// banner section
	b.WriteString(BannerStyle.Render(Banner))
	b.WriteString("\n\n")
	b.WriteString(DimStyle.Render(Tagline + " — "))
	b.WriteString(CodeStyle.Render("zettaw.ai"))
	b.WriteString(DimStyle.Render(" · v" + version.Version))
	b.WriteString("\n")
	if a.state == viewLoggedIn {
		b.WriteString(DimStyle.Render("signed in as "))
		b.WriteString(CodeStyle.Render(a.userFullName()))
		if a.user != nil && a.user.Email != "" {
			b.WriteString(DimStyle.Render(" · "))
			b.WriteString(DimStyle.Render(a.user.Email))
		}
		if a.plan != nil {
			b.WriteString(DimStyle.Render(" · plan "))
			b.WriteString(CodeStyle.Render(a.plan.Name))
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
	if a.quitArmed {
		b.WriteString(ErrorStyle.Render("press q again to quit"))
	} else {
		b.WriteString(DimStyle.Render("tab / ↑ ↓ to move · enter to choose · q to quit"))
	}

	return Box.Render(b.String())
}

const (
	// boxChrome is what Box consumes horizontally: 2 border columns +
	// 4 padding columns (Padding(0, 2) = 2 each side).
	boxChrome = 6
	// minInner is the floor for the content width; below this the banner
	// itself would wrap, so the box overflows rather than squash.
	minInner = 40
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

func (a *App) viewUsage() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("usage"))
	b.WriteString("\n")
	if a.usage != nil || a.plan != nil {
		if a.plan != nil {
			b.WriteString("  plan           " + CodeStyle.Render(a.plan.Name) + "\n")
			if a.plan.CreditLimit > 0 {
				b.WriteString("  credits        " + CodeStyle.Render(formatCredits(a.usage)) +
					DimStyle.Render(" / ") + formatNum(a.plan.CreditLimit) + "\n")
			}
			if !a.plan.RenewsAt.IsZero() {
				b.WriteString("  renews         " + DimStyle.Render(a.plan.RenewsAt.Format("Jan 2, 2006")) + "\n")
			}
		}
		if a.usage != nil && a.usage.PeriodStart != nil && a.usage.PeriodEnd != nil {
			b.WriteString("  period         " + DimStyle.Render(
				a.usage.PeriodStart.Format("Jan 2")+" – "+a.usage.PeriodEnd.Format("Jan 2, 2006")) + "\n")
		}
		if a.usage != nil && len(a.usage.ByModel) > 0 {
			b.WriteString("\n  " + TitleStyle.Render("by model") + "\n")
			for _, m := range a.usage.ByModel {
				fmt.Fprintf(&b, "  %-22s %s\n", m.Model, formatNum(m.Credits))
			}
		}
	} else {
		b.WriteString(DimStyle.Render("loading…"))
	}
	return b.String()
}

func (a *App) viewModels() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("models"))
	b.WriteString("\n")
	if len(a.models) == 0 {
		b.WriteString(DimStyle.Render("loading…"))
	} else {
		fmt.Fprintf(&b, "  %-28s %12s %12s\n",
			DimStyle.Render("model"), DimStyle.Render("input"), DimStyle.Render("output"))
		for _, m := range a.models {
			fmt.Fprintf(&b, "  %-28s %12s %12s\n",
				CodeStyle.Render(m.Name), m.InputPrice, m.OutputPrice)
		}
		b.WriteString("\n" + DimStyle.Render("prices per 1M tokens in USD"))
	}
	return b.String()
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

// formatCredits renders credits used; nil usage shows zero.
func formatCredits(u *auth.Usage) string {
	if u == nil {
		return "0"
	}
	return formatNum(u.Credits)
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

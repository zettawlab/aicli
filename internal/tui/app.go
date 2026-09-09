package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/code/internal/auth"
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
	tabDashboard = iota
	tabLogin
	tabUsage
	tabModels
	tabLaunch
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
		plan   *auth.Plan
		usage  *auth.Usage
		models []auth.Model
	}
)

// NewApp builds the root model, starting on the login option.
func NewApp(a *auth.Client, openURL func(string) error) *App {
	return &App{
		auth:  a,
		cfg:   authEnv{OpenURL: openURL},
		state: viewLoggedOut,
		sel:   tabLogin,
		tab:   tabLogin,
	}
}

// loginTimeout bounds the whole device-code flow; device codes typically
// live 5–15 minutes.
const loginTimeout = 10 * time.Minute

// Init implements tea.Model.
func (a *App) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = m.Width, m.Height
		return a, nil

	case tea.KeyMsg:
		switch m.String() {
		case "ctrl+c":
			if a.login != nil && a.login.cancel != nil {
				a.login.cancel()
			}
			return a, tea.Quit
		case "tab", "down", "j", "right", "l":
			a.moveSel(1)
			return a, nil
		case "shift+tab", "up", "k", "left", "h":
			a.moveSel(-1)
			return a, nil
		case "enter":
			return a, a.onEnter()
		case "esc":
			// esc aborts a pending login; elsewhere it's a no-op so users
			// don't quit the app by reflex.
			if a.state == viewPolling {
				if a.login != nil && a.login.cancel != nil {
					a.login.cancel()
				}
				a.login = nil
				a.state = viewLoginPrompt
				return a, nil
			}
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
		a.tab = tabDashboard
		a.sel = tabDashboard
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
		a.plan = m.plan
		a.usage = m.usage
		a.models = m.models
		return a, nil
	}
	return a, nil
}

// moveSel moves the highlight cursor over allowed options.
func (a *App) moveSel(dir int) {
	n := len(TabLabels)
	for i := 1; i <= n; i++ {
		t := ((a.sel+dir*i)%n + n) % n
		if a.selAllowed(t) {
			a.sel = t
			return
		}
	}
}

// selAllowed reports whether an option can be highlighted in the current
// state.
func (a *App) selAllowed(t int) bool {
	if a.state == viewLoggedIn {
		return true
	}
	// logged out: only login makes sense
	return t == tabLogin
}

// onEnter handles the enter key for the current state: choose the
// highlighted option (or start login when logged out).
func (a *App) onEnter() tea.Cmd {
	switch a.state {
	case viewLoggedOut, viewLoginPrompt:
		a.loginStarted = true
		a.err = ""
		return a.Login()
	case viewLoggedIn:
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

// fetchUsageCmd loads plan, usage, and model pricing in one background call;
// partial failures degrade to whatever is present.
func (a *App) fetchUsageCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		plan, _ := a.auth.FetchPlan(ctx)
		usage, _ := a.auth.FetchUsage(ctx)
		models, _ := a.auth.FetchModels(ctx)
		return usageLoadedMsg{plan: plan, usage: usage, models: models}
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
	b.WriteString("\n")

	// options section
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(OptionList(a.selForView(), a.tabForView(), inner))
	b.WriteString("\n")

	// content section
	b.WriteString(divider(inner))
	b.WriteString("\n")
	b.WriteString(a.viewContent())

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
		return a.viewLogin()
	case viewPolling:
		return a.viewPolling()
	case viewLoggedIn:
		return a.viewTab()
	}
	return ""
}

// tabForView highlights the login option while the device flow runs; once
// signed in the stored tab index rules.
func (a *App) tabForView() int {
	if a.state != viewLoggedIn {
		return tabLogin
	}
	return a.tab
}

// selForView pins the cursor to login while logged out or polling.
func (a *App) selForView() int {
	if a.state != viewLoggedIn {
		return tabLogin
	}
	return a.sel
}

// viewTab renders the content for the active option.
func (a *App) viewTab() string {
	switch a.tab {
	case tabDashboard:
		return a.viewDashboard()
	case tabLogin:
		return a.viewAccount()
	case tabUsage:
		return a.viewUsage()
	case tabModels:
		return a.viewModels()
	case tabLaunch:
		return a.viewLaunch()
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

// viewDashboard is the default signed-in view: current plan and its details.
func (a *App) viewDashboard() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("dashboard"))
	b.WriteString("\n")

	if a.user != nil {
		name := a.user.Name
		if name == "" {
			name = a.user.PreferredUsername
		}
		if name == "" {
			name = a.user.Username
		}
		if name == "" {
			name = a.user.Email
		}
		if name != "" {
			b.WriteString("  user    " + CodeStyle.Render(name) + "\n")
		}
	}

	if a.plan != nil {
		b.WriteString("  plan    " + CodeStyle.Render(a.plan.Name) + "\n")
		if a.plan.Description != "" {
			b.WriteString("          " + DimStyle.Render(a.plan.Description) + "\n")
		}
		if a.plan.CreditLimit > 0 {
			b.WriteString("  credits " + formatCredits(a.usage) + " / " + formatNum(a.plan.CreditLimit) + "\n")
		}
		if !a.plan.RenewsAt.IsZero() {
			b.WriteString("  renews  " + DimStyle.Render(a.plan.RenewsAt.Format("Jan 2, 2006")) + "\n")
		}
	} else {
		b.WriteString("  plan    " + DimStyle.Render("loading…") + "\n")
	}
	b.WriteString("\n" + DimStyle.Render("tab / ← → to switch options"))
	return b.String()
}

// viewAccount is the login option once signed in: whoami.
func (a *App) viewAccount() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("account"))
	b.WriteString("\n")
	b.WriteString(SuccessStyle.Render("✓ signed in"))
	b.WriteString("\n")
	if a.user != nil {
		name := a.user.Name
		if name == "" {
			name = a.user.PreferredUsername
		}
		if name == "" {
			name = a.user.Username
		}
		if name == "" {
			name = a.user.Email
		}
		if name != "" {
			b.WriteString("  user    " + CodeStyle.Render(name) + "\n")
		}
		if a.user.Email != "" {
			b.WriteString("  email   " + DimStyle.Render(a.user.Email) + "\n")
		}
	}
	b.WriteString("\n" + DimStyle.Render("tokens are stored in your user config dir"))
	return b.String()
}

func (a *App) viewUsage() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("usage"))
	b.WriteString("\n")
	if a.usage != nil {
		b.WriteString("  credits used   " + CodeStyle.Render(formatCredits(a.usage)) + "\n")
		if a.usage.PeriodStart != nil && a.usage.PeriodEnd != nil {
			b.WriteString("  period         " + DimStyle.Render(
				a.usage.PeriodStart.Format("Jan 2")+" – "+a.usage.PeriodEnd.Format("Jan 2, 2006")) + "\n")
		}
		if len(a.usage.ByModel) > 0 {
			b.WriteString("\n  " + TitleStyle.Render("by model") + "\n")
			for _, m := range a.usage.ByModel {
				fmt.Fprintf(&b, "  %-22s %s\n", m.Model, formatNum(m.Credits))
			}
		}
	} else if a.plan != nil {
		b.WriteString("  credits used   " + CodeStyle.Render(formatCredits(a.usage)) + "\n")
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

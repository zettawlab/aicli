// keys_ui.go is the api key tab: the one API key this device uses for
// agents launched from the CLI. The key is created at login and rotated
// automatically; the tab shows it (masked until revealed), its status, and
// the proxy settings to use it with other tools.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/code/internal/auth"
)

// keysState is the api key tab: this device's key as stored locally, its
// server-side record, and whether the raw key is revealed.
type keysState struct {
	device  *auth.DeviceKey
	info    *auth.ApiKey // server view (status, last use); nil when unreachable
	err     string
	reveal  bool
	loading bool
}

// apiKeyLoadedMsg carries this device's key after ensure/refresh.
type apiKeyLoadedMsg struct {
	device *auth.DeviceKey
	info   *auth.ApiKey
	err    error
}

// loadAPIKeyCmd makes sure this device has a usable key (creating or
// rotating it if needed) and fetches its server-side status.
func (a *App) loadAPIKeyCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dashboardTimeout)
		defer cancel()
		dk, err := a.auth.EnsureDeviceKey(ctx)
		if err != nil {
			return apiKeyLoadedMsg{device: a.auth.DeviceKey(), err: err}
		}
		info, err := a.auth.GetKey(ctx, dk.ID)
		if err != nil {
			// status is informational; the stored key still works offline
			return apiKeyLoadedMsg{device: dk}
		}
		return apiKeyLoadedMsg{device: dk, info: info}
	}
}

// keysKey routes a key press on the api key tab. The bool reports whether
// the key was consumed; the command, if any, is returned to run.
func (a *App) keysKey(key string) (bool, tea.Cmd) {
	ks := a.keys
	switch key {
	case "s", "enter":
		ks.reveal = !ks.reveal
		return true, nil
	case "r":
		ks.loading = true
		return true, a.loadAPIKeyCmd()
	}
	return false, nil
}

// viewKeys renders the api key tab.
func (a *App) viewKeys() string {
	var b strings.Builder
	b.WriteString(TitleStyle.Render("api key"))
	b.WriteString("\n")
	ks := a.keys
	if ks == nil || (ks.device == nil && ks.loading) {
		b.WriteString(DimStyle.Render("loading…"))
		return b.String()
	}
	if ks.err != "" {
		b.WriteString(ErrorStyle.Render(ks.err) + "\n")
	}
	dk := ks.device
	if dk == nil {
		b.WriteString(DimStyle.Render("no key on this device — press r to retry, or log in again"))
		return b.String()
	}

	row := func(label, value string) {
		fmt.Fprintf(&b, "  %s %s\n", DimStyle.Render(pad(label, 10)), value)
	}
	key := maskKey(dk.Key)
	if ks.reveal {
		key = dk.Key
	}
	row("key", CodeStyle.Render(key))
	row("name", dk.Name)
	if info := ks.info; info != nil {
		row("status", keyStatusText(*info))
		lastUsed := "never"
		if info.LastUsedAt != nil {
			lastUsed = ago(*info.LastUsedAt)
		}
		row("last used", DimStyle.Render(lastUsed))
		row("created", DimStyle.Render(info.CreatedAt.Local().Format("2006-01-02")))
	} else {
		row("status", DimStyle.Render("unknown (server unreachable)"))
	}
	row("expires", DimStyle.Render(dk.ExpiresAt.Local().Format("2006-01-02")+
		" · renews automatically"))

	b.WriteString("\n" + DimStyle.Render("use it with other agents:") + "\n")
	fmt.Fprintf(&b, "  %s\n", CodeStyle.Render("base url  "+a.auth.ProxyURL()))
	b.WriteString("\n" + DimStyle.Render("one key per device, created at login · logout deletes it"))
	if ks.loading {
		b.WriteString("\n" + DimStyle.Render("refreshing…"))
	}
	return b.String()
}

// maskKey keeps the "ztw_" marker and the last 4 characters visible.
func maskKey(k string) string {
	if len(k) <= 12 {
		return strings.Repeat("•", len(k))
	}
	head := k[:4]
	if !strings.HasPrefix(k, "ztw_") {
		head = k[:2]
	}
	return head + strings.Repeat("•", 16) + k[len(k)-4:]
}

// ago renders a past instant coarsely: "just now", "5m ago", "3h ago", "2d ago".
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// keyStatusText colors a key's status.
func keyStatusText(k auth.ApiKey) string {
	switch k.Status {
	case auth.KeyActive:
		return SuccessStyle.Render("active")
	case auth.KeyExpired:
		return ErrorStyle.Render("expired")
	default:
		return ErrorStyle.Render("revoked")
	}
}

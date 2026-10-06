// keys_ui.go is the api keys tab: key list, create flow (name → expiry →
// confirm → one-time raw key), and revoke confirmation.
package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/code/internal/auth"
)

// keysKey routes a key press on the api keys tab. The bool reports whether
// the key was consumed; the command, if any, is returned to run.
func (a *App) keysKey(key string) (bool, tea.Cmd) {
	ks := a.keys

	// create form: owns input, navigation, and confirm
	if ks.creating {
		switch key {
		case "esc":
			ks.creating = false
			ks.step = 0
			ks.input = ""
			ks.created = nil
			ks.err = ""
			ks.revokeConfirm = -1
			return true, nil
		case "enter":
			return true, a.keysEnter()
		case "up", "k", "shift+tab":
			if ks.step > 0 && !ks.createBusy {
				ks.step--
			}
			return true, nil
		case "down", "j", "tab":
			if ks.step < 1 && !ks.createBusy {
				ks.step++
			}
			return true, nil
		case "backspace":
			if ks.step <= 1 && !ks.createBusy && len(ks.input) > 0 {
				ks.input = ks.input[:len(ks.input)-1]
			}
			return true, nil
		}
		// expiry step picks from createExpiries with 0–3
		if ks.step == 1 && len(key) == 1 && key >= "0" && key <= "3" {
			ks.input = createExpiries[key[0]-'0']
			ks.step = 2
			return true, nil
		}
		// typing at the label / expiry days steps
		if ks.step <= 1 && !ks.createBusy && len(key) == 1 && key >= "0" && key <= "9" ||
			ks.step <= 1 && !ks.createBusy && isLabelChar(key) {
			if ks.step == 1 || len(ks.input) < 64 {
				ks.input += key
			}
			return true, nil
		}
		return true, nil
	}

	// revoke confirmation: enter confirms, anything else cancels
	if ks.revokeConfirm >= 0 {
		idx := ks.revokeConfirm
		ks.revokeConfirm = -1
		if key == "enter" && idx < len(ks.keys) {
			return true, a.revokeKeyCmd(ks.keys[idx].ID)
		}
		return true, nil
	}

	// list browsing (up/down move the key cursor; keys not consumed fall
	// through to the root handler)
	switch key {
	case "up", "k":
		if ks.sel > 0 {
			ks.sel--
		}
		return true, nil
	case "down", "j":
		if ks.sel < len(ks.keys)-1 {
			ks.sel++
		}
		return true, nil
	case "enter":
		if ks.sel < len(ks.keys) {
			key0 := ks.keys[ks.sel]
			if key0.Status != auth.KeyRevoked && key0.Status != auth.KeyExpired {
				ks.revokeConfirm = ks.sel
			}
		}
		return true, nil
	case "n":
		ks.creating = true
		ks.step = 0
		ks.input = ""
		ks.created = nil
		ks.err = ""
		return true, nil
	case "r":
		return true, a.fetchKeysCmd()
	}
	return false, nil
}

// isLabelChar reports whether key can appear in a key label.
func isLabelChar(key string) bool {
	if len(key) != 1 {
		return false
	}
	c := key[0]
	return c == '-' || c == '_' || c == '.' || c == '/' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// keysEnter runs the create form's enter action per step.
func (a *App) keysEnter() tea.Cmd {
	ks := a.keys
	switch ks.step {
	case 0: // name done
		if strings.TrimSpace(ks.input) == "" {
			ks.err = "name is required"
			return nil
		}
		ks.keyName = strings.TrimSpace(ks.input)
		ks.step = 1
		ks.input = ""
		ks.err = ""
	case 1: // expiry days done
		days := 0
		for _, c := range ks.input {
			if c < '0' || c > '9' {
				days = 0
				break
			}
			days = days*10 + int(c-'0')
		}
		if days <= 0 {
			ks.err = "expiry must be a positive number of days"
			return nil
		}
		if days > 365*5 {
			ks.err = "expiry too far out (max 5 years)"
			return nil
		}
		ks.step = 2
		ks.err = ""
	case 2: // confirm: submit
		days := 0
		for _, c := range ks.input {
			if c < '0' || c > '9' {
				days = 0
				break
			}
			days = days*10 + int(c-'0')
		}
		if days <= 0 {
			ks.step = 1
			ks.err = "expiry must be a positive number of days"
			return nil
		}
		name := ks.keyName
		expires := time.Now().AddDate(0, 0, days).UTC()
		ks.createBusy = true
		return a.createKeyCmd(name, expires)
	}
	return nil
}

// viewKeys renders the api keys tab.
func (a *App) viewKeys() string {
	if a.keys == nil {
		a.keys = &keysState{revokeConfirm: -1}
		return DimStyle.Render("loading…")
	}
	if a.keys.creating {
		return a.viewKeyCreate()
	}

	var b strings.Builder
	b.WriteString(TitleStyle.Render("api keys"))
	b.WriteString("\n")
	if a.keys.err != "" {
		b.WriteString(ErrorStyle.Render(a.keys.err) + "\n")
	}
	if len(a.keys.keys) == 0 && a.keys.created == nil {
		b.WriteString("\n" + DimStyle.Render("no api keys yet — press ") + CodeStyle.Render("n") +
			DimStyle.Render(" to create one"))
		return b.String()
	}

	b.WriteString("\n")
	fmt.Fprintf(&b, "  %-20s %-14s %-10s %s\n",
		DimStyle.Render("name"), DimStyle.Render("prefix"), DimStyle.Render("status"), DimStyle.Render("expires"))
	for i, k := range a.keys.keys {
		cursor := "  "
		if i == a.keys.sel {
			cursor = "▸ "
		}
		status := keyStatusText(k)
		line := fmt.Sprintf("%s%-20s %-14s %-10s %s",
			cursor, k.Name, CodeStyle.Render(k.KeyPrefix), status.render, k.ExpiresAt.Format("2006-01-02"))
		if i == a.keys.sel && a.keys.revokeConfirm == i {
			b.WriteString(ErrorStyle.Render(line+"   ← press enter again to revoke") + "\n")
			continue
		}
		if i == a.keys.sel {
			line = TabChosenStyle.Render(line)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n" + DimStyle.Render("n create · enter revoke · r refresh") +
		DimStyle.Render(" · raw key shown once at creation"))
	return b.String()
}

// keyStatusText colors a key row's status cell.
func keyStatusText(k auth.ApiKey) struct{ render string } {
	switch k.Status {
	case auth.KeyActive:
		return struct{ render string }{SuccessStyle.Render("active")}
	case auth.KeyExpired:
		return struct{ render string }{ErrorStyle.Render("expired")}
	default:
		return struct{ render string }{DimStyle.Render("revoked")}
	}
}

// viewKeyCreate renders the stepped create form.
func (a *App) viewKeyCreate() string {
	ks := a.keys
	var b strings.Builder
	b.WriteString(TitleStyle.Render("create api key"))
	b.WriteString("\n")

	switch ks.step {
	case 0:
		b.WriteString(DimStyle.Render("name (unique among your keys):") + "\n")
		b.WriteString(CodeStyle.Render(ks.input) + cursorGlyph)
	case 1:
		b.WriteString(DimStyle.Render("expires in days — choose or type:") + "\n")
		for j, e := range createExpiries {
			marker := " "
			if ks.input == e {
				marker = "▸"
			}
			fmt.Fprintf(&b, "  %s %s  %s\n", marker, CodeStyle.Render(string(rune('0'+j))),
				DimStyle.Render(e+" days"))
		}
		if ks.input != "" && !slices.Contains(createExpiries, ks.input) {
			b.WriteString(CodeStyle.Render(ks.input) + DimStyle.Render(" days") + cursorGlyph)
		}
	case 2:
		name := ks.keyName
		fmt.Fprintf(&b, "  %s  %s\n", DimStyle.Render("name"), CodeStyle.Render(name))
		fmt.Fprintf(&b, "  %s  %s\n", DimStyle.Render("expires in"), CodeStyle.Render(ks.input+" days"))
		b.WriteString("\n" + ErrorStyle.Render("the raw key is shown once — copy it now") + "\n")
		if ks.createBusy {
			b.WriteString("\n" + BrandSpinner(spinnerFrames[0]) + DimStyle.Render("  creating…"))
		} else {
			b.WriteString("\n" + DimStyle.Render("press ") + CodeStyle.Render("enter") +
				DimStyle.Render(" to create · ") + CodeStyle.Render("esc") + DimStyle.Render(" to cancel"))
		}
		return b.String()
	case 3:
		if ks.created != nil {
			b.WriteString(SuccessStyle.Render("✓ key created") + "\n\n")
			b.WriteString(DimStyle.Render("copy it now — it is shown only once:") + "\n")
			b.WriteString(CodeStyle.Render(ks.created.Key) + "\n")
			b.WriteString("\n" + DimStyle.Render("press ") + CodeStyle.Render("esc") +
				DimStyle.Render(" to go back to the list"))
		}
		return b.String()
	}
	if ks.err != "" {
		b.WriteString("\n" + ErrorStyle.Render(ks.err))
	}
	return b.String()
}

// cursorGlyph is the text caret rendered after the active input.
var cursorGlyph = DimStyle.Render("▌")

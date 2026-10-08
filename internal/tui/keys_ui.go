// keys_ui.go is the api keys tab: key list with [create] and [delete]
// buttons, a stepped create flow (name → expiry selector → confirm →
// one-time raw key), and a delete confirmation.
package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/zettawlab/code/internal/auth"
)

// button styles: the focused one gets the brand bar, the rest a subtle frame.
var (
	ButtonFocused = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#0B1116")).
			Background(BrandColor).
			Bold(true).
			Padding(0, 2)

	ButtonIdle = lipgloss.NewStyle().
			Foreground(DimColor).
			Padding(0, 2)
)

// expiryOptions are the preset lifetimes offered in the create flow.
const (
	stepName    = 0
	stepExpiry  = 1
	stepConfirm = 2
	stepDone    = 3
)

// expiryOptions are the lifetimes offered at the expiry step, surfaced as
// options rather than typed digits.
var expiryOptions = []struct {
	label string
	days  int
}{
	{"7 days", 7},
	{"30 days", 30},
	{"90 days", 90},
	{"1 year", 365},
}

// keysKey routes a key press on the api keys tab. The bool reports whether
// the key was consumed; the command, if any, is returned to run.
func (a *App) keysKey(key string) (bool, tea.Cmd) {
	ks := a.keys

	// create form: owns navigation and confirm
	if ks.creating {
		return a.createFormKey(key)
	}

	// delete confirmation: enter confirms, up/down move the target row,
	// anything else cancels
	if ks.deleteConfirm >= 0 {
		switch key {
		case "enter":
			idx := ks.deleteConfirm
			ks.deleteConfirm = -1
			if idx < len(ks.keys) {
				return true, a.deleteKeyCmd(ks.keys[idx].ID)
			}
			return true, nil
		case "up", "k":
			if ks.deleteConfirm > 0 {
				ks.deleteConfirm--
			}
			return true, nil
		case "down", "j":
			if ks.deleteConfirm < len(ks.keys)-1 {
				ks.deleteConfirm++
			}
			return true, nil
		}
		ks.deleteConfirm = -1
		return true, nil
	}

	// buttons bar and list share one vertical cursor: rows 0-1 are the
	// create/delete buttons, rows 2+ the key list (row r → key r-2).
	// Row ids run 0..maxRow where maxRow = 1+len(keys).
	maxRow := 1 + len(ks.keys)
	if maxRow < 1 {
		maxRow = 1
	}
	switch key {
	case "up", "k":
		if ks.btn > 0 {
			ks.btn--
		} else if maxRow > 0 {
			ks.btn = maxRow
		}
		ks.remember()
		return true, nil
	case "down", "j", "tab":
		if ks.btn < maxRow {
			ks.btn++
		} else {
			ks.btn = 0
		}
		ks.remember()
		return true, nil
	case "left":
		// "left" navigates inside the keys tab only between the create and
		// delete buttons (delete ← create); every other time it is "back to
		// menu", which the root handler owns — report unhandled
		if ks.btn == 1 {
			ks.btn = 0
			return true, nil
		}
		return false, nil
	case "right":
		if ks.btn == 0 && len(ks.keys) > 0 { // create → delete
			ks.btn = 1
		}
		return true, nil
	case "enter":
		return true, a.keysButtonEnter()
	case "r":
		return true, a.fetchKeysCmd()
	}
	return false, nil
}

// keyCursor maps the cursor row to the list index, -1 when on a button.
func (ks *keysState) keyCursor() int {
	if ks.btn >= 2 {
		return ks.btn - 2
	}
	return -1
}

// remember tracks the last list row the cursor visited; delete at the row's
// position even after moving back up to the button bar.
func (ks *keysState) remember() {
	if i := ks.keyCursor(); i >= 0 {
		ks.lastKey = i
	}
}

// keysButtonEnter activates the focused button (enter on list rows arms the
// delete confirm).
func (a *App) keysButtonEnter() tea.Cmd {
	ks := a.keys
	switch {
	case ks.btn == 0: // [create]
		ks.creating = true
		ks.step = stepName
		ks.input = ""
		ks.keyName = ""
		ks.created = nil
		ks.err = ""
		ks.expiryIdx = 1 // default 30 days
		return nil
	case ks.btn == 1: // [delete]: aims at the last highlighted list row
		idx := ks.lastKey
		if idx < 0 || idx >= len(ks.keys) {
			ks.err = "select a key row first (↓)"
			return nil
		}
		ks.deleteConfirm = idx
		ks.err = ""
		return nil
	default:
		// enter on a key row: arm the delete confirm on that row
		if idx := ks.keyCursor(); idx >= 0 && idx < len(ks.keys) {
			ks.deleteConfirm = idx
			ks.err = ""
		}
		return nil
	}
}

// createFormKey handles keys while the create form is open.
func (a *App) createFormKey(key string) (bool, tea.Cmd) {
	ks := a.keys
	if key == "esc" {
		ks.creating = false
		ks.step = stepName
		ks.input = ""
		ks.created = nil
		ks.err = ""
		return true, nil
	}
	if ks.step == stepDone {
		// any key dismisses the one-time-key screen
		ks.creating = false
		ks.created = nil
		return true, a.fetchKeysCmd()
	}
	if key == "enter" {
		return true, a.keysEnter()
	}
	switch ks.step {
	case stepName:
		switch {
		case key == "backspace":
			if len(ks.input) > 0 {
				ks.input = ks.input[:len(ks.input)-1]
			}
			return true, nil
		case isLabelChar(key):
			if len(ks.input) < 64 {
				ks.input += key
			}
			return true, nil
		}
	case stepExpiry:
		switch {
		case key == "up", key == "k":
			if ks.expiryIdx > 0 {
				ks.expiryIdx--
			}
			return true, nil
		case key == "down", key == "j":
			if ks.expiryIdx < len(expiryOptions)-1 {
				ks.expiryIdx++
			}
			return true, nil
		}
	}
	return true, nil
}

// keysEnter advances the create form on enter.
func (a *App) keysEnter() tea.Cmd {
	ks := a.keys
	switch ks.step {
	case stepName:
		if strings.TrimSpace(ks.input) == "" {
			ks.err = "name is required"
			return nil
		}
		ks.keyName = strings.TrimSpace(ks.input)
		ks.step = stepExpiry
		ks.err = ""
	case stepExpiry:
		ks.step = stepConfirm
		ks.err = ""
	case stepConfirm:
		name := ks.keyName
		expires := time.Now().AddDate(0, 0, expiryOptions[ks.expiryIdx].days).UTC()
		ks.createBusy = true
		return a.createKeyCmd(name, expires)
	}
	return nil
}

// viewKeys renders the api keys tab: buttons row, key table, hints.
func (a *App) viewKeys() string {
	if a.keys == nil {
		a.keys = &keysState{deleteConfirm: -1, lastKey: -1}
		return DimStyle.Render("loading…")
	}
	if a.keys.creating {
		return a.viewKeyCreate()
	}

	ks := a.keys
	var b strings.Builder
	b.WriteString(TitleStyle.Render("api keys"))
	b.WriteString("\n")
	if ks.err != "" {
		b.WriteString(ErrorStyle.Render(ks.err) + "\n")
	}

	// buttons row
	createBtn := ButtonIdle.Render("[create]")
	deleteBtn := ButtonIdle.Render("[delete]")
	switch ks.btn {
	case 0:
		createBtn = ButtonFocused.Render("c create")
	case 1:
		deleteBtn = ButtonFocused.Render("d delete")
	}
	b.WriteString("  " + createBtn + "  " + deleteBtn + "\n\n")

	if len(ks.keys) == 0 {
		b.WriteString(DimStyle.Render("no api keys yet — pick [create]"))
		return b.String()
	}

	// table without column separators
	fmt.Fprintf(&b, "  %s %s %s %s\n",
		DimStyle.Render(pad("name", 20)), DimStyle.Render(pad("prefix", 14)),
		DimStyle.Render(pad("status", 9)), DimStyle.Render("expires"))
	for i, k := range ks.keys {
		if i == ks.deleteConfirm {
			b.WriteString(ErrorStyle.Render(fmt.Sprintf("  %-20s %-14s %s    ← enter again deletes · anything cancels",
				k.Name, k.KeyPrefix, keyStatusText(k).render())) + "\n")
			continue
		}
		cursor := "  "
		if ks.keyCursor() == i {
			cursor = "▸ "
		}
		fmt.Fprintf(&b, "  %s %s\n",
			cursor+pad(k.Name, 18),
			padStyled(CodeStyle.Render(k.KeyPrefix), 14)+" "+
				padStyled(keyStatusText(k).render(), 9)+" "+k.ExpiresAt.Format("2006-01-02"))
	}
	b.WriteString("\n" + DimStyle.Render("↑↓ move · create enters form · delete asks twice · r refresh") +
		DimStyle.Render(" · deleted gone permanently · raw key shown once"))
	return b.String()
}

// keyStatusText colors a key row's status cell.
func keyStatusText(k auth.ApiKey) statusCell {
	switch k.Status {
	case auth.KeyActive:
		return statusCell{SuccessStyle.Render("active")}
	case auth.KeyExpired:
		return statusCell{ErrorStyle.Render("expired")}
	default:
		return statusCell{DimStyle.Render("revoked")}
	}
}

// statusCell is one styled status text.
type statusCell struct{ v string }

func (s statusCell) render() string { return s.v }

// viewKeyCreate renders the stepped create form.
func (a *App) viewKeyCreate() string {
	ks := a.keys
	var b strings.Builder
	b.WriteString(TitleStyle.Render("create api key"))
	b.WriteString("\n")

	if ks.step == stepDone {
		b.WriteString(SuccessStyle.Render("✓ key created") + "\n\n")
		b.WriteString(DimStyle.Render("copy it now — it is shown only once:") + "\n")
		b.WriteString(CodeStyle.Render(ks.created.Key) + "\n")
		b.WriteString("\n" + DimStyle.Render("press ") + CodeStyle.Render("any key") +
			DimStyle.Render(" to go back to the list"))
		return b.String()
	}

	// step indicator dots
	steps := []string{"name", "expiry", "confirm"}
	for i, s := range steps {
		dot := "○"
		if i <= ks.step {
			dot = "●"
		}
		if i > 0 {
			b.WriteString(DimStyle.Render(" → "))
		}
		b.WriteString(DimStyle.Render(dot + " " + s))
	}
	b.WriteString("\n")

	switch ks.step {
	case stepName:
		b.WriteString("\n" + DimStyle.Render("name (unique among your keys):") + "\n")
		b.WriteString(CodeStyle.Render(ks.input) + cursorGlyph + "\n")
		b.WriteString("\n" + DimStyle.Render("enter next · esc cancel"))
	case stepExpiry:
		b.WriteString("\n" + DimStyle.Render("expires after — ↑↓ choose:") + "\n")
		for i, o := range expiryOptions {
			if i == ks.expiryIdx { // focused row
				fmt.Fprintf(&b, "  ▸ %s\n", ButtonFocused.Render(o.label))
				continue
			}
			fmt.Fprintf(&b, "    %s\n", ButtonIdle.Render(o.label))
		}
	case stepConfirm:
		fmt.Fprintf(&b, "\n  %s  %s\n",
			DimStyle.Render("name"), CodeStyle.Render(ks.keyName))
		fmt.Fprintf(&b, "  %s  %s\n",
			DimStyle.Render("expires"), CodeStyle.Render(expiryOptions[ks.expiryIdx].label))
		b.WriteString("\n" + ErrorStyle.Render("the raw key is shown once — copy it") + "\n")
	}
	if ks.err != "" {
		b.WriteString("\n" + ErrorStyle.Render(ks.err))
	}
	if ks.createBusy {
		b.WriteString("\n" + BrandSpinner(spinnerFrames[0]) + DimStyle.Render("  creating…"))
	}
	b.WriteString("\n" + DimStyle.Render("enter select · esc cancel"))
	return b.String()
}

// cursorGlyph is the text caret rendered after the active input.
var cursorGlyph = DimStyle.Render("▌")

// isLabelChar reports whether key can appear in a key label.
func isLabelChar(key string) bool {
	if len(key) != 1 {
		return false
	}
	c := key[0]
	return c == '-' || c == '_' || c == '.' || c == '/' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

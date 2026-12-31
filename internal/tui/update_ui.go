// update_ui.go tells the user about a newer zettaw release. Installing it is
// `zettaw upgrade`, outside the app.
package tui

import (
	"context"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/aicli/internal/update"
	"github.com/zettawlab/aicli/internal/version"
)

// newVersionMsg carries the tag of a release newer than this build.
type newVersionMsg string

// updateCheckTimeout bounds the lookup of the latest release.
const updateCheckTimeout = 10 * time.Second

// checkUpdateCmd looks for a newer release once, in the background. It is nil
// for development builds and when ZETTAW_NO_UPDATE_CHECK is set. A failed
// lookup is not worth a message: the next start tries again.
func checkUpdateCmd() tea.Cmd {
	current := version.Short()
	if !update.IsRelease(current) || os.Getenv("ZETTAW_NO_UPDATE_CHECK") != "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()
		latest, err := update.New().Latest(ctx)
		if err != nil || !update.Newer(latest, current) {
			return nil
		}
		return newVersionMsg(latest)
	}
}

// NewVersion is the newer release found while the app ran, or "".
func (a *App) NewVersion() string { return a.newVersion }

// updateLine is the heading's alert about a newer release, or "".
func (a *App) updateLine() string {
	if a.newVersion == "" {
		return ""
	}
	return WarnStyle.Render(a.newVersion+" is available") + DimStyle.Render(" · run ") + CodeStyle.Render("zettaw upgrade")
}

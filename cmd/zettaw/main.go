// Command zettaw is the CLI app for zettaw.ai: login, usage, plans, checkout.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/code/internal/agents"
	"github.com/zettawlab/code/internal/auth"
	"github.com/zettawlab/code/internal/config"
	"github.com/zettawlab/code/internal/tui"
)

func main() {
	cfg := config.Load()

	ctx := context.Background()
	authClient, err := auth.NewClient(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "zettaw: %v\n", err)
		os.Exit(1)
	}
	if err := authClient.Load(); err != nil {
		// unreadable credentials shouldn't brick the CLI; user can re-login
		fmt.Fprintf(os.Stderr, "zettaw: warning: %v\n", err)
	}

	app := tui.NewApp(authClient, openURL, cfg.SettingsPath)
	p := tea.NewProgram(app, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "zettaw: %v\n", err)
		os.Exit(1)
	}

	// Launching an agent quits the TUI first; run it here with the terminal
	// already restored from the alt screen.
	if id := app.LaunchAgent(); id != "" {
		if err := launchAgent(authClient, cfg, id); err != nil {
			fmt.Fprintf(os.Stderr, "zettaw: %v\n", err)
			os.Exit(1)
		}
	}
}

// launchAgent starts the chosen agent attached to this terminal, pointed at
// the zettaw proxy with this device's API key (created or rotated here if
// needed) and the chosen model from settings, when set.
func launchAgent(authClient *auth.Client, cfg config.Config, id string) error {
	ag := agents.ByID(id)
	if ag == nil {
		return fmt.Errorf("unknown agent %q", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dk, err := authClient.EnsureDeviceKey(ctx)
	if err != nil {
		return fmt.Errorf("%w (log in again to create this device's key)", err)
	}
	model := ""
	if s, err := config.LoadSettings(cfg.SettingsPath); err == nil {
		model = s.Model
	}
	return ag.Command(cfg.ProxyURL, dk.Key, model).Run()
}

// openURL opens the default browser at the verification URI. Unsupported
// platforms return an error which the TUI ignores (user opens link manually).
func openURL(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default: // linux, *bsd
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

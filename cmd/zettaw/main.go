// Command zettaw is the CLI app for zettaw.ai: login, usage, plans, checkout.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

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

	// Launching claude quits the TUI first; run it here with the terminal
	// already restored from the alt screen.
	if app.LaunchPending() {
		if err := launchClaude(authClient, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "zettaw: %v\n", err)
			os.Exit(1)
		}
	}
}

// launchClaude starts the claude CLI attached to this terminal, pointed at
// the zettaw proxy with this device's API key (created or rotated here if
// needed). The chosen model from settings, when set, is passed through as
// ANTHROPIC_MODEL.
func launchClaude(authClient *auth.Client, cfg config.Config) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dk, err := authClient.EnsureDeviceKey(ctx)
	if err != nil {
		return fmt.Errorf("%w (log in again to create this device's key)", err)
	}
	cmd := exec.Command("claude")
	env := []string{
		"ANTHROPIC_BASE_URL=" + cfg.ProxyURL,
		// sent as "Authorization: Bearer"; the proxy accepts gateway keys there
		"ANTHROPIC_AUTH_TOKEN=" + dk.Key,
	}
	if s, err := config.LoadSettings(cfg.SettingsPath); err == nil && s.Model != "" {
		env = append(env, "ANTHROPIC_MODEL="+s.Model)
	}
	// drop inherited Anthropic credentials/endpoints so ours are the only ones
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") ||
			strings.HasPrefix(kv, "ANTHROPIC_AUTH_TOKEN=") ||
			strings.HasPrefix(kv, "ANTHROPIC_BASE_URL=") ||
			strings.HasPrefix(kv, "ANTHROPIC_MODEL=") {
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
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

// Command zettaw is the CLI app for zettaw.ai: login, usage, packages, checkout.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
	"github.com/zettawlab/aicli/internal/tui"
	"github.com/zettawlab/aicli/internal/update"
	"github.com/zettawlab/aicli/internal/version"
)

const usage = `zettaw — connect your ai coding agents to zettaw.ai

Usage:
  zettaw              open the interactive app
  zettaw upgrade      install the latest version
  zettaw --version    print the version
  zettaw --help       show this help
`

func main() {
	// flags are handled before anything touches the network or terminal
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-v", "version":
			fmt.Println(version.Long())
			return
		case "--help", "-h", "help":
			fmt.Print(usage)
			return
		case "upgrade", "update":
			if len(os.Args) > 2 {
				fmt.Fprintf(os.Stderr, "zettaw: upgrade takes no arguments\n")
				os.Exit(2)
			}
			if err := upgrade(); err != nil {
				fmt.Fprintf(os.Stderr, "zettaw: upgrade: %v\n", err)
				os.Exit(1)
			}
			return
		default:
			fmt.Fprintf(os.Stderr, "zettaw: unknown argument %q\n\n%s", os.Args[1], usage)
			os.Exit(2)
		}
	}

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
		if err := launchAgent(authClient, id, app.LaunchSettings()); err != nil {
			fmt.Fprintf(os.Stderr, "zettaw: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if v := app.NewVersion(); v != "" {
		fmt.Fprintf(os.Stderr, "zettaw %s is available (you have %s). Run `zettaw upgrade` to install it.\n", v, version.Short())
	}
}

// upgradeTimeout bounds `zettaw upgrade`, a password prompt included.
const upgradeTimeout = 10 * time.Minute

// upgrade replaces this binary with the latest release.
func upgrade() error {
	// an interrupt cancels the download, so that its temporary file is removed
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, upgradeTimeout)
	defer cancel()

	current := version.Short()
	if !update.IsRelease(current) {
		return fmt.Errorf("this is a development build (%s); install a release with: curl -fsSL https://cli.zettaw.ai/install.sh | sh", current)
	}
	up := update.New()
	latest, err := up.Latest(ctx)
	if err != nil {
		return err
	}
	if !update.Newer(latest, current) {
		fmt.Printf("zettaw %s is up to date\n", current)
		return nil
	}
	target, err := update.Executable()
	if err != nil {
		return err
	}
	fmt.Printf("upgrading zettaw %s to %s…\n", current, latest)
	if err := up.Install(ctx, latest, target); err != nil {
		return err
	}
	fmt.Printf("upgraded %s to %s\n", target, latest)
	return nil
}

// launchAgent starts the chosen agent attached to this terminal, pointed at
// the zettaw proxy with this device's API key (created or rotated here if
// needed) and the model the agents tab showed.
func launchAgent(authClient *auth.Client, id string, l agents.Launch) error {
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
	l.APIKey = dk.Key
	cmd, cleanup, err := ag.Command(l)
	if err != nil {
		return err
	}
	defer cleanup()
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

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
  zettaw                                       open the interactive app
  zettaw <agent> [--model <id>] [arguments]    run an agent without opening the app
  zettaw login                                 sign in
  zettaw logout                                sign out and delete this device's key
  zettaw usage [--json]                        show credit and what is left of your packages
  zettaw packages [--json]                     list your packages and the ones on sale
  zettaw models [--json]                       list models, prices and what pays for them
  zettaw models use <model>                    choose the model agents run with
  zettaw upgrade                               install the latest version
  zettaw --version                             print the version
  zettaw --help                                show this help

Agents: claude, codex, pi, goose

--model (-m) takes a model id, or any part of one that matches a single model,
for this run only. Without it the agent runs with the model shown in the app.
Arguments after it go to the agent unchanged:

  zettaw claude --model opus-5-6
  zettaw claude -p "explain this repo"
  zettaw codex exec "fix the failing test"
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
			if _, ok := commands[os.Args[1]]; ok {
				os.Exit(runCommandNamed(os.Args[1], os.Args[2:]))
			}
			if ag := agents.ByID(os.Args[1]); ag != nil {
				os.Exit(runAgent(ag, os.Args[2:]))
			}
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
		code, err := launchAgent(authClient, id, app.LaunchSettings())
		if err != nil {
			code = fail(err)
		}
		os.Exit(code)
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

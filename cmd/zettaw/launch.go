// launch.go runs a coding agent in this terminal: the one chosen in the app,
// or the one named on the command line (`zettaw claude --model opus-5-6`).
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
)

// prepareTimeout bounds the requests made before an agent starts.
const prepareTimeout = 20 * time.Second

// usageError is a mistake in the command line; zettaw exits with 2 for it.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// fail reports err on stderr and returns the exit code for it.
func fail(err error) int {
	if signedOut(err) {
		err = errors.New("you are not signed in; run `zettaw login`")
	}
	fmt.Fprintf(os.Stderr, "zettaw: %v\n", err)
	if errors.As(err, &usageError{}) {
		return 2
	}
	return 1
}

// agentArgs splits what follows the agent's name into zettaw's own --model
// option, which has to come first, and the arguments for the agent. A "--"
// right after zettaw's options is dropped: it marks the rest as the agent's.
func agentArgs(args []string) (model string, rest []string, err error) {
	for len(args) > 0 {
		name, value, inline := strings.Cut(args[0], "=")
		if name != "--model" && name != "-m" {
			break
		}
		args = args[1:]
		if !inline {
			if len(args) == 0 {
				return "", nil, usageError{name + " needs a model"}
			}
			value, args = args[0], args[1:]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return "", nil, usageError{name + " needs a model"}
		}
		model = value
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	return model, args, nil
}

// runAgent is `zettaw <agent> [--model <id>] [agent arguments]`. It returns
// the exit code, the agent's own once it has run.
func runAgent(ag *agents.Agent, args []string) int {
	model, rest, err := agentArgs(args)
	if err != nil {
		return fail(err)
	}
	if !ag.Installed() {
		return fail(fmt.Errorf("%s is not installed; install it with: %s", ag.Name, ag.Install))
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()
	cfg, client, loadErr, err := connect(ctx)
	if err := cmp.Or(err, loadErr); err != nil {
		return fail(err)
	}
	settings, err := config.LoadSettings(cfg.SettingsPath)
	if err != nil && model == "" {
		return fail(err)
	}
	l, err := pickModel(ctx, client, model, settings.Model)
	if err != nil {
		return fail(err)
	}
	l.ProxyURL, l.Extra = client.ProxyURL(), rest
	code, err := launchAgent(client, ag.ID, l)
	if err != nil {
		return fail(err)
	}
	return code
}

// catalog is the part of auth.Client that choosing a model needs.
type catalog interface {
	FetchModels(context.Context) ([]auth.Model, error)
	FetchUsage(context.Context) (*auth.Usage, error)
}

// pickModel returns the launch settings for the model asked for on the command
// line, else the saved one, else the default the app shows. When the catalog
// can't be loaded, a model named by the user is used unchecked.
func pickModel(ctx context.Context, c catalog, asked, saved string) (agents.Launch, error) {
	models, err := c.FetchModels(ctx)
	if err != nil {
		name := asked
		if name == "" {
			name = saved
		}
		if name == "" || signedOut(err) {
			return agents.Launch{}, err
		}
		fmt.Fprintf(os.Stderr, "zettaw: warning: could not check that %s is available: %v\n", name, err)
		return agents.Launch{Model: name}, nil
	}

	var m auth.Model
	switch {
	case asked != "":
		if m, err = findModel(models, asked); err != nil {
			return agents.Launch{}, err
		}
	case saved != "":
		if m, err = savedModel(models, saved); err != nil {
			return agents.Launch{}, err
		}
	default:
		// without usage the default could spend credit a package would cover
		usage, err := c.FetchUsage(ctx)
		if err != nil {
			return agents.Launch{}, fmt.Errorf("could not choose a default model, pass --model: %w", err)
		}
		id := auth.DefaultModel(models, usage)
		i := slices.IndexFunc(models, func(m auth.Model) bool { return m.ID == id })
		if i < 0 {
			return agents.Launch{}, errors.New("nothing pays for any model; buy a package or turn on extra usage in the app")
		}
		m = models[i]
	}
	return agents.Launch{Model: m.ID, ContextWindow: m.ContextWindow, MaxOutputTokens: m.MaxOutputTokens}, nil
}

// findModel returns the one model that name stands for.
func findModel(models []auth.Model, name string) (auth.Model, error) {
	switch found := auth.MatchModels(models, name); len(found) {
	case 0:
		return auth.Model{}, usageError{fmt.Sprintf("no model matches %q; available: %s", name, modelIDs(models))}
	case 1:
		return found[0], nil
	default:
		return auth.Model{}, usageError{fmt.Sprintf("%q matches more than one model: %s", name, modelIDs(found))}
	}
}

// savedModel returns the model saved in the settings; older versions saved its
// display name.
func savedModel(models []auth.Model, saved string) (auth.Model, error) {
	i := slices.IndexFunc(models, func(m auth.Model) bool { return m.ID == saved })
	if i < 0 {
		i = slices.IndexFunc(models, func(m auth.Model) bool { return m.Name == saved })
	}
	if i < 0 {
		return auth.Model{}, fmt.Errorf("%s is no longer available; choose another with `zettaw models use <model>`", saved)
	}
	return models[i], nil
}

// modelIDs lists the ids of ms in alphabetical order.
func modelIDs(ms []auth.Model) string {
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	slices.Sort(ids)
	return strings.Join(ids, ", ")
}

// launchAgent runs the agent attached to this terminal, pointed at the zettaw
// proxy with this device's API key (created or rotated here if needed), and
// returns its exit code. err is set only when the agent could not be run.
func launchAgent(authClient *auth.Client, id string, l agents.Launch) (code int, err error) {
	ag := agents.ByID(id)
	if ag == nil {
		return 0, fmt.Errorf("unknown agent %q", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()
	dk, err := authClient.EnsureDeviceKey(ctx)
	if err != nil {
		return 0, fmt.Errorf("%w (log in again to create this device's key)", err)
	}
	l.APIKey = dk.Key

	// From here on a signal must not end zettaw before cleanup has removed the
	// launch files, one of which can hold the API key.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)

	cmd, cleanup, err := ag.Command(l)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	return runCommand(cmd, sigs)
}

// runCommand runs cmd to its end and returns its exit code: 128 plus the
// signal number when a signal ended it, as shells report it.
func runCommand(cmd *exec.Cmd, sigs <-chan os.Signal) (int, error) {
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-sigs:
				// ctrl+c reaches the agent from the terminal already, and a
				// second one makes some agents quit at once
				if s != os.Interrupt {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0, err
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), nil
	}
	return exit.ExitCode(), nil
}

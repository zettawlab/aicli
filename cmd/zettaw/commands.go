// commands.go holds the commands that do what a tab of the app does, without
// opening it: sign in and out, and print usage, packages and models.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
	"github.com/zettawlab/aicli/internal/tui"
)

// commands maps a command's name to what runs it.
var commands = map[string]func(args []string) error{
	"login":    runLogin,
	"logout":   runLogout,
	"usage":    runUsage,
	"packages": runPackages,
	"models":   runModels,
}

// runCommandNamed runs one of commands and returns the exit code.
func runCommandNamed(name string, args []string) int {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		fmt.Print(usage)
		return 0
	}
	if err := commands[name](args); err != nil {
		return fail(err)
	}
	return 0
}

// connect returns a client with the stored session. loadErr is set when the
// stored credentials can't be read; the client is then signed out.
func connect(ctx context.Context) (cfg config.Config, client *auth.Client, loadErr, err error) {
	cfg = config.Load()
	client, err = auth.NewClient(ctx, cfg)
	if err != nil {
		return cfg, nil, nil, err
	}
	return cfg, client, client.Load(), nil
}

// signedOut reports whether err means that the user has to sign in.
func signedOut(err error) bool {
	return errors.Is(err, auth.ErrNotLoggedIn) || errors.Is(err, auth.ErrSessionExpired)
}

// noArgs refuses arguments for a command that takes none.
func noArgs(name string, args []string) error {
	if len(args) > 0 {
		return usageError{name + " takes no arguments"}
	}
	return nil
}

// jsonFlag reads the arguments of a command whose only option is --json.
func jsonFlag(name string, args []string) (bool, error) {
	for _, a := range args {
		if a != "--json" {
			return false, usageError{fmt.Sprintf("%s: unknown argument %q", name, a)}
		}
	}
	return len(args) > 0, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// orEmpty makes a missing list print as [] rather than null.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// runLogin is `zettaw login`: the device login, and this device's API key.
func runLogin(args []string) error {
	if err := noArgs("login", args); err != nil {
		return err
	}
	// waiting for the user is bounded by the code's own expiry
	ctx := context.Background()
	_, client, loadErr, err := connect(ctx)
	if err != nil {
		return err
	}
	if loadErr != nil {
		fmt.Fprintf(os.Stderr, "zettaw: warning: %v\n", loadErr)
	}
	done := "already signed in"
	if _, err := client.AccessToken(ctx); err != nil {
		if !signedOut(err) {
			return err
		}
		dev, err := client.BeginLogin(ctx)
		if err != nil {
			return err
		}
		link := cmp.Or(dev.VerificationURIComplete, dev.VerificationURI)
		fmt.Printf("Open this link and confirm the code %s:\n\n  %s\n\nWaiting…\n", dev.UserCode, link)
		_ = openURL(link) // the link is on screen if there is no browser
		if _, err := client.PollLogin(ctx, dev); err != nil {
			return err
		}
		done = "signed in"
	}
	keyCtx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	if _, err := client.EnsureDeviceKey(keyCtx); err != nil {
		if done == "signed in" {
			_ = client.Logout() // as in the app: no half-finished sign-in
		}
		return fmt.Errorf("could not set up this device's API key: %w", err)
	}
	if u, err := client.UserInfo(keyCtx); err == nil {
		if who := cmp.Or(u.Email, u.Name, u.Username); who != "" {
			done += " as " + who
		}
	}
	fmt.Println(done)
	return nil
}

// revokeTimeout bounds deleting the key at logout.
const revokeTimeout = 5 * time.Second

// runLogout is `zettaw logout`. It signs out locally even when this device's
// key can't be deleted.
func runLogout(args []string) error {
	if err := noArgs("logout", args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()
	_, client, loadErr, err := connect(ctx)
	if err != nil {
		return err
	}
	if loadErr == nil && client.Tokens() == nil {
		fmt.Println("not signed in")
		return nil
	}
	keyCtx, keyCancel := context.WithTimeout(ctx, revokeTimeout)
	defer keyCancel()
	if err := client.RevokeDeviceKey(keyCtx); err != nil {
		fmt.Fprintf(os.Stderr, "zettaw: warning: this device's API key was not deleted: %v\n", err)
	}
	if err := client.Logout(); err != nil {
		return err
	}
	fmt.Println("signed out")
	return nil
}

// runUsage is `zettaw usage [--json]`.
func runUsage(args []string) error {
	asJSON, err := jsonFlag("usage", args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()
	_, client, loadErr, err := connect(ctx)
	if err := cmp.Or(err, loadErr); err != nil {
		return err
	}
	var (
		u                   *auth.Usage
		credit              *auth.Credit
		subs                []auth.Subscription
		history             *auth.UsageHistory
		usageErr, creditErr error
		wg                  sync.WaitGroup
	)
	wg.Go(func() { u, usageErr = client.FetchUsage(ctx) })
	wg.Go(func() { credit, creditErr = client.FetchCredit(ctx) })
	// these only add detail
	wg.Go(func() { subs, _ = client.FetchSubscriptions(ctx) })
	wg.Go(func() { history, _ = client.FetchUsageHistory(ctx, tui.LocalTZ()) })
	wg.Wait()
	if err := cmp.Or(usageErr, creditErr); err != nil {
		return err
	}
	if !asJSON {
		fmt.Print(tui.PrintUsage(u, credit, subs, history))
		return nil
	}
	u.Packages = orEmpty(u.Packages)
	out := struct {
		Usage   *auth.Usage        `json:"usage"`
		Credit  *auth.Credit       `json:"credit"`
		History *auth.UsageHistory `json:"history"`
	}{u, credit, history}
	return printJSON(out)
}

// runPackages is `zettaw packages [--json]`.
func runPackages(args []string) error {
	asJSON, err := jsonFlag("packages", args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()
	_, client, loadErr, err := connect(ctx)
	if err := cmp.Or(err, loadErr); err != nil {
		return err
	}
	var (
		catalog             []auth.Package
		subs                []auth.Subscription
		catalogErr, subsErr error
		wg                  sync.WaitGroup
	)
	wg.Go(func() { catalog, catalogErr = client.FetchPackages(ctx) })
	wg.Go(func() { subs, subsErr = client.FetchSubscriptions(ctx) })
	wg.Wait()
	if err := cmp.Or(catalogErr, subsErr); err != nil {
		return err
	}
	if !asJSON {
		fmt.Print(tui.PrintPackages(catalog, subs))
		return nil
	}
	out := struct {
		Held   []auth.Subscription `json:"held"`
		OnSale []auth.Package      `json:"on_sale"`
	}{orEmpty(subs), orEmpty(catalog)}
	return printJSON(out)
}

// payerNames is how --json names what pays for a model.
var payerNames = map[auth.Payer]string{
	auth.PayerNone:    "none",
	auth.PayerPackage: "package",
	auth.PayerCredit:  "credit",
	auth.PayerFree:    "free",
}

// listedModel is one model of `zettaw models --json`. PaidBy is left out when
// usage could not be loaded.
type listedModel struct {
	auth.Model
	PaidBy   string `json:"paid_by,omitempty"`
	Selected bool   `json:"selected"`
}

// listModels is the catalog as --json prints it, priciest first.
func listModels(models []auth.Model, u *auth.Usage, selected string) []listedModel {
	out := make([]listedModel, 0, len(models))
	for _, m := range auth.SortModels(models) {
		l := listedModel{Model: m, Selected: m.ID == selected}
		if u != nil {
			l.PaidBy = payerNames[u.PayerFor(m)]
		}
		out = append(out, l)
	}
	return out
}

// runModels is `zettaw models [--json]` and `zettaw models use <model>`.
func runModels(args []string) error {
	use := len(args) > 0 && args[0] == "use"
	asJSON := false
	if use {
		if len(args) != 2 || args[1] == "" || strings.HasPrefix(args[1], "-") {
			return usageError{"models use needs one model"}
		}
	} else {
		var err error
		if asJSON, err = jsonFlag("models", args); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), prepareTimeout)
	defer cancel()
	cfg, client, loadErr, err := connect(ctx)
	if err := cmp.Or(err, loadErr); err != nil {
		return err
	}
	var (
		models              []auth.Model
		u                   *auth.Usage
		modelsErr, usageErr error
		wg                  sync.WaitGroup
	)
	wg.Go(func() { models, modelsErr = client.FetchModels(ctx) })
	wg.Go(func() { u, usageErr = client.FetchUsage(ctx) })
	wg.Wait()
	if modelsErr != nil {
		return modelsErr
	}
	if usageErr != nil {
		fmt.Fprintf(os.Stderr, "zettaw: warning: could not check what pays for each model: %v\n", usageErr)
	}
	if use {
		return useModel(cfg.SettingsPath, models, u, args[1])
	}

	settings, err := config.LoadSettings(cfg.SettingsPath)
	if err != nil {
		return err
	}
	selected := ""
	if settings.Model != "" {
		if m, err := savedModel(models, settings.Model); err != nil {
			fmt.Fprintf(os.Stderr, "zettaw: warning: %v\n", err)
		} else {
			selected = m.ID
		}
	} else if u != nil {
		selected = auth.DefaultModel(models, u)
	}
	if asJSON {
		return printJSON(listModels(models, u, selected))
	}
	fmt.Print(tui.PrintModels(models, u, selected))
	return nil
}

// useModel saves the model that name stands for as the one agents run with.
func useModel(settingsPath string, models []auth.Model, u *auth.Usage, name string) error {
	m, err := findModel(models, name)
	if err != nil {
		return err
	}
	if err := config.SaveSettings(settingsPath, config.Settings{Model: m.ID}); err != nil {
		return err
	}
	fmt.Println("model set to " + m.ID)
	if u != nil {
		switch u.PayerFor(m) {
		case auth.PayerNone:
			fmt.Fprintln(os.Stderr, "zettaw: warning: it is not in your packages, so requests are refused until you turn on extra usage in the app's usage tab")
		case auth.PayerCredit:
			fmt.Fprintln(os.Stderr, "zettaw: note: it uses credit")
		}
	}
	return nil
}

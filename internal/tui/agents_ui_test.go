package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/auth"
)

// agentsApp is an app on the focused agents tab with every agent installed
// and "old-model" saved.
func agentsApp(t *testing.T) *App {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex", "opencode", "goose"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	if !agents.All[0].Installed() {
		t.Fatal("stub agent not found")
	}
	return &App{auth: &auth.Client{}, state: viewLoggedIn, tab: tabAgents, sel: tabAgents, focus: true,
		chosen: "old-model", width: 120, height: 40}
}

func TestLaunchBlockedWhenModelGone(t *testing.T) {
	a := agentsApp(t)
	press(a, "enter")
	if a.launchAgent != "" {
		t.Fatal("launched before the saved model was checked")
	}
	a.Update(usageLoadedMsg{models: []auth.Model{{ID: "new-model", Name: "New"}}})
	press(a, "enter")
	if a.launchAgent != "" || a.modelName() != "" || a.chosen != "old-model" {
		t.Fatalf("launch = %q, model = %q, chosen = %q", a.launchAgent, a.modelName(), a.chosen)
	}
	wantIn(t, a.headerMetaLine(), "old-model is no longer available")
	wantIn(t, a.viewAgents(), "old-model is gone")
	wantIn(t, a.viewModels(), "old-model is no longer available")

	// choosing a model that exists unblocks the launch
	a.tab = tabModels
	press(a, "enter")
	a.tab = tabAgents
	press(a, "enter")
	if a.launchAgent == "" || a.LaunchSettings().Model != "new-model" {
		t.Errorf("launch = %q with model %q", a.launchAgent, a.LaunchSettings().Model)
	}
}

func TestLaunchAllowedWhenCatalogFails(t *testing.T) {
	a := agentsApp(t)
	a.Update(usageLoadedMsg{modelsErr: os.ErrDeadlineExceeded})
	press(a, "enter")
	if a.launchAgent == "" || a.LaunchSettings().Model != "old-model" {
		t.Errorf("a failed catalog fetch blocked the launch: %q", a.notice)
	}
}

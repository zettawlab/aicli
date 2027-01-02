package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/auth"
	"github.com/zettawlab/aicli/internal/config"
)

// Mistakes are reported before anything touches the network.
func TestCommandArguments(t *testing.T) {
	t.Setenv("ZETTAW_ISSUER", "http://127.0.0.1:1")
	for _, line := range []string{
		"login now", "logout --all", "usage --jsn", "packages apex", "models opus",
		"models use", "models use a b", "models use --json",
	} {
		args := strings.Fields(line)
		if err := commands[args[0]](args[1:]); !errors.As(err, &usageError{}) {
			t.Errorf("%s: err = %v, want a usage error", line, err)
		}
	}
}

func TestCommandsDoNotHideAgents(t *testing.T) {
	for name := range commands {
		if agents.ByID(name) != nil {
			t.Errorf("agent %q is hidden by a command", name)
		}
		if !strings.Contains(usage, "zettaw "+name) {
			t.Errorf("%s is missing from --help", name)
		}
	}
}

func TestListModelsJSON(t *testing.T) {
	price := 2.0
	m := auth.Model{ID: "glm-5-4"}
	m.Pricing.InputPrice = &price
	u := &auth.Usage{Packages: []auth.PackageUsage{{AllowedModels: []string{"glm-5-4"}}}}
	for _, c := range []struct {
		usage *auth.Usage
		paid  any
	}{{u, "package"}, {nil, nil}} {
		data, err := json.Marshal(listModels([]auth.Model{m}, c.usage, "glm-5-4"))
		if err != nil {
			t.Fatal(err)
		}
		var got []map[string]any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got[0]["id"] != "glm-5-4" || got[0]["paid_by"] != c.paid || got[0]["selected"] != true {
			t.Errorf("json = %s", data)
		}
	}
}

func TestUseModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	models := []auth.Model{{ID: "claude-opus-5-6"}, {ID: "glm-5-3"}, {ID: "glm-5-4"}}
	if err := useModel(path, models, nil, "opus"); err != nil {
		t.Fatal(err)
	}
	if err := useModel(path, models, nil, "glm"); err == nil {
		t.Error("an ambiguous name was accepted")
	}
	if s, err := config.LoadSettings(path); err != nil || s.Model != "claude-opus-5-6" {
		t.Errorf("saved %q, err %v", s.Model, err)
	}
}

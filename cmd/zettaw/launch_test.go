package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/zettawlab/aicli/internal/agents"
	"github.com/zettawlab/aicli/internal/auth"
)

func TestAgentArgs(t *testing.T) {
	for _, c := range []struct {
		in    string
		model string
		rest  string
		bad   bool
	}{
		{in: ""},
		{in: "--model opus-5-6", model: "opus-5-6"},
		{in: "--model=opus-5-6 -p hi", model: "opus-5-6", rest: "-p hi"},
		{in: "-m glm exec hi", model: "glm", rest: "exec hi"},
		{in: "-p hi --model x", rest: "-p hi --model x"},
		{in: "-- --model x", rest: "--model x"},
		{in: "-m glm -- -p -- hi", model: "glm", rest: "-p -- hi"},
		{in: "--model", bad: true},
		{in: "--model=", bad: true},
		{in: "--model -p hi", bad: true},
	} {
		model, rest, err := agentArgs(strings.Fields(c.in))
		if (err != nil) != c.bad {
			t.Errorf("%q: err = %v", c.in, err)
			continue
		}
		if c.bad && !errors.As(err, &usageError{}) {
			t.Errorf("%q: %v is not a usage error", c.in, err)
		}
		if model != c.model || !slices.Equal(rest, strings.Fields(c.rest)) {
			t.Errorf("%q: model %q, rest %q", c.in, model, rest)
		}
	}
}

// An agent named like one of zettaw's commands could not be launched.
func TestAgentNamesAreNotCommands(t *testing.T) {
	for _, name := range []string{"version", "help", "upgrade", "update"} {
		if agents.ByID(name) != nil {
			t.Errorf("agent %q is hidden by a command", name)
		}
	}
}

type stubCatalog struct {
	models   []auth.Model
	usage    *auth.Usage
	err      error
	usageErr error
}

func (s stubCatalog) FetchModels(context.Context) ([]auth.Model, error) { return s.models, s.err }
func (s stubCatalog) FetchUsage(context.Context) (*auth.Usage, error)   { return s.usage, s.usageErr }

func TestPickModel(t *testing.T) {
	up := stubCatalog{
		models: []auth.Model{
			{ID: "claude-opus-5-6", Name: "Claude Opus", ContextWindow: 1000, MaxOutputTokens: 100},
			{ID: "glm-5-3", Name: "GLM"}, {ID: "glm-5-4", Name: "GLM new"},
		},
		usage: &auth.Usage{Packages: []auth.PackageUsage{{AllowedModels: []string{"glm-5-4"}}}},
	}
	price := 1.0
	for i := range up.models {
		up.models[i].Pricing.InputPrice = &price
	}
	noUsage := up
	noUsage.usageErr = errors.New("boom")
	down := stubCatalog{err: errors.New("offline")}
	expired := stubCatalog{err: auth.ErrSessionExpired}

	for name, c := range map[string]struct {
		cat          stubCatalog
		asked, saved string
		want, err    string
		usage        bool
	}{
		"asked beats saved":      {cat: up, asked: "opus-5-6", saved: "glm-5-3", want: "claude-opus-5-6"},
		"ambiguous":              {cat: up, asked: "glm", err: "glm-5-3, glm-5-4", usage: true},
		"unknown":                {cat: up, asked: "gpt", err: "available: claude-opus-5-6", usage: true},
		"saved":                  {cat: noUsage, saved: "glm-5-3", want: "glm-5-3"},
		"saved as display name":  {cat: up, saved: "GLM", want: "glm-5-3"},
		"saved is gone":          {cat: up, saved: "glm-4", err: "no longer available"},
		"default":                {cat: up, want: "glm-5-4"},
		"default, usage unknown": {cat: noUsage, err: "pass --model"},
		"offline, asked":         {cat: down, asked: "glm-5-3", want: "glm-5-3"},
		"offline, saved":         {cat: down, saved: "glm-5-3", want: "glm-5-3"},
		"offline, no model":      {cat: down, err: "offline"},
		"session expired":        {cat: expired, asked: "glm-5-3", err: "session expired"},
	} {
		l, err := pickModel(context.Background(), c.cat, c.asked, c.saved)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err = %v, want %q", name, err, c.err)
			}
			if errors.As(err, &usageError{}) != c.usage {
				t.Errorf("%s: usage error = %v", name, !c.usage)
			}
			continue
		}
		if err != nil || l.Model != c.want {
			t.Errorf("%s: model %q, err %v", name, l.Model, err)
		}
	}

	l, err := pickModel(context.Background(), up, "opus", "")
	if err != nil || l.ContextWindow != 1000 || l.MaxOutputTokens != 100 {
		t.Errorf("limits not taken from the catalog: %+v, %v", l, err)
	}
}

func TestRunCommandExitCode(t *testing.T) {
	for script, want := range map[string]int{"exit 0": 0, "exit 7": 7, "kill -TERM $$": 128 + int(syscall.SIGTERM)} {
		code, err := runCommand(exec.Command("sh", "-c", script), nil)
		if err != nil || code != want {
			t.Errorf("%s: code %d, err %v", script, code, err)
		}
	}
	if _, err := runCommand(exec.Command("/nonexistent/agent"), nil); err == nil {
		t.Error("no error for a command that can't start")
	}
}

func TestRunCommandSignals(t *testing.T) {
	sigs := make(chan os.Signal, 2)
	sigs <- os.Interrupt // left to the terminal
	sigs <- syscall.SIGTERM
	code, err := runCommand(exec.Command("sleep", "30"), sigs)
	if err != nil || code != 128+int(syscall.SIGTERM) {
		t.Errorf("code %d, err %v: want SIGTERM passed on and the interrupt not", code, err)
	}
}

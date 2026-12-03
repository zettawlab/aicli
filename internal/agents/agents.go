// Package agents is the registry of coding agents the CLI can launch
// through the zettaw proxy: how to find each one, and the environment that
// points it at the proxy with this device's API key.
package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Agent describes one launchable coding agent.
type Agent struct {
	// ID is the stable identifier (also the default binary name).
	ID string
	// Name is the display name.
	Name string
	// Binary is the executable looked up on PATH.
	Binary string
	// Description is a one-line summary shown in the agents list.
	Description string
	// Install is the command that installs the agent.
	Install string
	// Env builds the variables that route the agent through the proxy.
	Env func(l Launch) []string
	// Strip lists inherited variables removed so the agent can't pick up
	// other credentials or endpoints.
	Strip []string
	// SettingsFlag, when set, is a CLI flag taking a settings JSON file
	// whose "env" block is written from Env. Agents whose own config files
	// can override process env (Claude Code's settings.json "env" beats
	// the environment) need this so the proxy settings always win.
	SettingsFlag string
}

// Launch is what an agent needs to run through the proxy.
type Launch struct {
	ProxyURL string
	APIKey   string
	// Model is the model id; "" leaves the agent's default.
	Model string
	// ContextWindow is the model's context size in tokens from the catalog;
	// 0 when unknown.
	ContextWindow int
}

// All is the supported agents, in display order.
var All = []Agent{
	{
		ID:          "claude",
		Name:        "Claude Code",
		Binary:      "claude",
		Description: "Anthropic's agentic coding CLI",
		Install:     "npm install -g @anthropic-ai/claude-code",
		Env: func(l Launch) []string {
			env := []string{
				"ANTHROPIC_BASE_URL=" + l.ProxyURL,
				// sent as "Authorization: Bearer"; the proxy accepts gateway keys there
				"ANTHROPIC_AUTH_TOKEN=" + l.APIKey,
				// blank out a key from the user's own config so it can't win
				"ANTHROPIC_API_KEY=",
			}
			// every model slot (main, tier aliases, background, subagents)
			// gets the chosen model: user config may name models the proxy
			// doesn't serve, and an empty value clears such an override
			for _, k := range claudeModelVars {
				env = append(env, k+"="+l.Model)
			}
			// Claude Code only knows Anthropic models' windows; for others
			// (glm-*) it warns and guesses. Tell it the catalog's real size
			// so auto-compact triggers at the right point.
			if l.ContextWindow > 0 {
				env = append(env, fmt.Sprintf("CLAUDE_CODE_MAX_CONTEXT_TOKENS=%d", l.ContextWindow))
			} else {
				env = append(env, "CLAUDE_CODE_MAX_CONTEXT_TOKENS=")
			}
			return env
		},
		Strip:        append([]string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_MAX_CONTEXT_TOKENS"}, claudeModelVars...),
		SettingsFlag: "--settings",
	},
}

// claudeModelVars are the Claude Code variables that select a model.
var claudeModelVars = []string{
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_FABLE_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"ANTHROPIC_SMALL_FAST_MODEL",
	"CLAUDE_CODE_SUBAGENT_MODEL",
}

// ByID returns the agent with id, or nil.
func ByID(id string) *Agent {
	for i := range All {
		if All[i].ID == id {
			return &All[i]
		}
	}
	return nil
}

// Path returns the agent's executable path, or "" when not installed.
func (a *Agent) Path() string {
	p, err := exec.LookPath(a.Binary)
	if err != nil {
		return ""
	}
	return p
}

// Installed reports whether the agent's binary is on PATH.
func (a *Agent) Installed() bool { return a.Path() != "" }

// Command builds the process that runs the agent attached to the current
// terminal, with inherited credentials stripped and proxy settings added.
// For agents with a SettingsFlag the settings also go into a private temp
// file passed via that flag; cleanup removes it and must be called once the
// process exits (it holds the API key).
func (a *Agent) Command(l Launch) (cmd *exec.Cmd, cleanup func(), err error) {
	env := a.Env(l)
	cleanup = func() {}
	var args []string
	if a.SettingsFlag != "" {
		path, err := writeSettings(env)
		if err != nil {
			return nil, nil, err
		}
		cleanup = func() { _ = os.Remove(path) }
		args = append(args, a.SettingsFlag, path)
	}
	cmd = exec.Command(a.Binary, args...)
	for _, kv := range os.Environ() {
		if !a.stripped(kv) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd, cleanup, nil
}

// writeSettings writes {"env": {...}} from KEY=VALUE pairs to a new 0600
// temp file and returns its path.
func writeSettings(env []string) (string, error) {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	data, err := json.Marshal(map[string]any{"env": m})
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "zettaw-agent-*.json") // CreateTemp uses 0600
	if err != nil {
		return "", fmt.Errorf("agents: settings file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", fmt.Errorf("agents: settings file: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("agents: settings file: %w", err)
	}
	return f.Name(), nil
}

func (a *Agent) stripped(kv string) bool {
	for _, k := range a.Strip {
		if strings.HasPrefix(kv, k+"=") {
			return true
		}
	}
	return false
}

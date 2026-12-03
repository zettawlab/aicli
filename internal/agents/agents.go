// Package agents is the registry of coding agents the CLI can launch
// through the zettaw proxy: how to find each one, and the environment that
// points it at the proxy with this device's API key.
package agents

import (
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
	Env func(proxyURL, apiKey, model string) []string
	// Strip lists inherited variables removed so the agent can't pick up
	// other credentials or endpoints.
	Strip []string
}

// All is the supported agents, in display order.
var All = []Agent{
	{
		ID:          "claude",
		Name:        "Claude Code",
		Binary:      "claude",
		Description: "Anthropic's agentic coding CLI",
		Install:     "npm install -g @anthropic-ai/claude-code",
		Env: func(proxyURL, apiKey, model string) []string {
			env := []string{
				"ANTHROPIC_BASE_URL=" + proxyURL,
				// sent as "Authorization: Bearer"; the proxy accepts gateway keys there
				"ANTHROPIC_AUTH_TOKEN=" + apiKey,
			}
			if model != "" {
				env = append(env, "ANTHROPIC_MODEL="+model)
			}
			return env
		},
		Strip: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL"},
	},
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
func (a *Agent) Command(proxyURL, apiKey, model string) *exec.Cmd {
	cmd := exec.Command(a.Binary)
	for _, kv := range os.Environ() {
		if !a.stripped(kv) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, a.Env(proxyURL, apiKey, model)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd
}

func (a *Agent) stripped(kv string) bool {
	for _, k := range a.Strip {
		if strings.HasPrefix(kv, k+"=") {
			return true
		}
	}
	return false
}

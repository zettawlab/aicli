// Package agents is the registry of coding agents the CLI can launch
// through the zettaw proxy: how to find each one, and the settings that
// point it at the proxy with this device's API key.
//
// The proxy forwards requests to the model's upstream without translating
// between API families, so an agent only works with models that are served
// on the endpoint it talks to (Agent.Wire).
package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// Agent describes one launchable coding agent.
type Agent struct {
	// ID is the stable identifier (also the default binary name).
	ID string
	// Name is the display name.
	Name string
	// Binary is the executable looked up on PATH.
	Binary string
	// Probe, when set, tells the agent apart from an unrelated program that
	// installs under the same binary name: it reports whether the output of
	// `<binary> --help` belongs to the agent.
	Probe func(help string) bool
	// Description is a one-line summary shown in the agents list.
	Description string
	// Install is the command that installs the agent.
	Install string
	// Wire is the proxy endpoint the agent talks to and the API family it
	// speaks, e.g. "Anthropic Messages · /v1/messages". The proxy doesn't
	// translate, so the chosen model must be served there.
	Wire string
	// NeedsModel reports that the agent must be told which model to use:
	// its own default is one the proxy doesn't serve. Command refuses to
	// launch it without a model.
	NeedsModel bool
	// Env builds the variables that route the agent through the proxy.
	Env func(l Launch) []string
	// Strip lists inherited variables removed so the agent can't pick up
	// other credentials or endpoints.
	Strip []string
	// Args returns command-line arguments that pin the agent to the launch
	// settings, for agents that take their routing as flags instead of (or
	// besides) environment variables.
	Args func(l Launch) []string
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
	// Model is the model id; "" leaves the agent's default (only agents
	// without NeedsModel have one the proxy could serve).
	Model string
	// ContextWindow is the model's context size in tokens from the catalog;
	// 0 when unknown.
	ContextWindow int
	// MaxOutputTokens is the model's largest response in tokens from the
	// catalog; 0 when unknown.
	MaxOutputTokens int
}

// All is the supported agents, in display order.
var All = []Agent{
	{
		ID:          "claude",
		Name:        "Claude Code",
		Binary:      "claude",
		Description: "Anthropic's agentic coding CLI",
		Install:     "npm install -g @anthropic-ai/claude-code",
		Wire:        "Anthropic Messages · /v1/messages",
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
	{
		ID:          "codex",
		Name:        "Codex CLI",
		Binary:      "codex",
		Description: "OpenAI's agentic coding CLI",
		Install:     "npm install -g @openai/codex",
		Wire:        "OpenAI Responses · /v1/responses",
		// Codex's own default is an OpenAI model id the proxy doesn't serve
		NeedsModel: true,
		Env: func(l Launch) []string {
			// the variable named by the provider's env_key below; Codex sends
			// its value as "Authorization: Bearer"
			return []string{keyEnv + "=" + l.APIKey}
		},
		Strip: []string{keyEnv},
		Args: func(l Launch) []string {
			// -c overrides win over the user's config.toml on every key the
			// launch relies on, so a provider defined there can't send the
			// requests or the key anywhere else; a project's .codex/config.toml
			// may not carry provider keys at all. The values are TOML, so
			// strings keep their double quotes in the argv.
			p := "model_providers." + codexProvider + "."
			args := []string{
				"--model", l.Model,
				"-c", `model_provider="` + codexProvider + `"`,
				// Codex refuses a provider whose name is empty
				"-c", p + `name="zettaw"`,
				"-c", p + `base_url=` + strconv.Quote(strings.TrimSuffix(l.ProxyURL, "/")+"/v1"),
				"-c", p + `env_key="` + keyEnv + `"`,
				// Codex talks to a provider only through the Responses API
				"-c", p + `wire_api="responses"`,
			}
			// zettaw's model ids aren't in Codex's catalog, so it warns and
			// sizes compaction from a guessed window; give it the real one
			if l.ContextWindow > 0 {
				args = append(args, "-c", fmt.Sprintf("model_context_window=%d", l.ContextWindow))
			}
			return args
		},
	},
	{
		ID:          "opencode",
		Name:        "OpenCode",
		Binary:      "opencode",
		Description: "Open-source coding agent",
		Install:     "npm install -g @opencode/cli",
		Wire:        "Anthropic Messages · /v1/messages",
		// its default is whatever model its config or hosted catalog picks
		NeedsModel: true,
		Env: func(l Launch) []string {
			return []string{
				keyEnv + "=" + l.APIKey,
				"OPENCODE_CONFIG_CONTENT=" + opencodeConfig(l),
				// never fall back to OpenCode's hosted free models: a zettaw
				// launch that loses its model must fail, not leave the proxy
				"OPENCODE_DISABLE_FREE_MODELS=1",
			}
		},
		// inherited config of the same rank would merge over the launch's
		Strip: []string{keyEnv, "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT"},
		Args: func(Launch) []string {
			// run against a private server: the shared background server
			// keeps the environment of whichever launch started it
			return []string{"--standalone"}
		},
	},
	{
		ID:          "goose",
		Name:        "Goose",
		Binary:      "goose",
		Description: "Open-source AI agent by Block",
		Install:     "brew install block-goose-cli",
		// Homebrew's `goose` is a database migration tool that installs the
		// same binary name; this agent's help lists its chat commands
		Probe: func(help string) bool { return strings.Contains(help, "session") },
		Wire:  "Anthropic Messages · /v1/messages",
		// its default model is an Anthropic one the proxy may not serve
		NeedsModel: true,
		Env: func(l Launch) []string {
			return []string{
				"GOOSE_PROVIDER=anthropic",
				"GOOSE_MODEL=" + l.Model,
				// Goose's Anthropic provider appends /v1/messages to the host
				"ANTHROPIC_HOST=" + strings.TrimSuffix(l.ProxyURL, "/"),
				"ANTHROPIC_API_KEY=" + l.APIKey,
				// keep secrets out of the OS keychain; env-provided ones are
				// not persisted anyway
				"GOOSE_DISABLE_KEYRING=1",
				// the catalog knows zettaw model ids (models.dev); pin the
				// window in case a future id is missing from it
				ifv(l.ContextWindow, "GOOSE_CONTEXT_LIMIT=%d"),
				ifv(l.MaxOutputTokens, "GOOSE_MAX_TOKENS=%d"),
			}
		},
		// the launch env wins over the user's config for every variable it
		// sets; these inherited ones could otherwise redirect requests or
		// credentials to another endpoint
		Strip: []string{
			"GOOSE_PROVIDER", "GOOSE_MODEL", "GOOSE_CONTEXT_LIMIT", "GOOSE_MAX_TOKENS",
			"ANTHROPIC_HOST", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN",
			"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENAI_HOST", "OPENAI_BASE_PATH",
		},
	},
}

// The "zettaw" provider id each launch defines in its agent's config, and
// keyEnv the variable the agents read the proxy key from.
const (
	codexProvider    = "zettaw"
	opencodeProvider = "zettaw"
	keyEnv           = "ZETTAW_API_KEY"
)

// ifv renders fmt.Sprintf(format, v) when v is set, and drops the variable
// otherwise ("" values would override a user's working setting).
func ifv(v int, format string) string {
	if v == 0 {
		return ""
	}
	return fmt.Sprintf(format, v)
}

// opencodeConfigTmpl is the OpenCode configuration opencodeConfig fills;
// every dynamic value is JSON-encoded before it goes in.
const opencodeConfigTmpl = `{
  "$schema": "https://opencode.ai/config.json",
  "provider": { "zettaw": {
    "npm": "@ai-sdk/anthropic",
    "name": "zettaw",
    "options": %s,
    "models": { %s: {
      "name": %s,
      "limit": %s,
      "options": %s
    } }
  } },
  "model": %s
}`

// opencodeConfig is the configuration the launch injects with
// OPENCODE_CONFIG_CONTENT: one provider routed to the proxy's Anthropic
// endpoint, with the chosen model declared under it (OpenCode only offers
// models that are declared). OpenCode deep-merges it over the user's own
// config, where settings on a model beat settings on its provider — so the
// routing is set on both levels. The key itself stays in the environment:
// OpenCode substitutes {env:NAME} references when it loads the config.
// Verified against OpenCode 2.2.
func opencodeConfig(l Launch) string {
	opts, _ := json.Marshal(map[string]string{
		"baseURL": strings.TrimSuffix(l.ProxyURL, "/") + "/v1",
		"apiKey":  "{env:" + keyEnv + "}",
	})
	limit, _ := json.Marshal(struct {
		Context int `json:"context,omitempty"`
		Output  int `json:"output,omitempty"`
	}{l.ContextWindow, l.MaxOutputTokens})
	model, _ := json.Marshal(l.Model)
	ref, _ := json.Marshal(opencodeProvider + "/" + l.Model)
	return fmt.Sprintf(opencodeConfigTmpl, opts, model, model, limit, opts, ref)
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

// Path returns the agent's executable path, or "" when not installed — for
// agents with a Probe, also when the program found under that name is a
// different one. The view asks on every redraw, so each Probe answer is
// cached for its executable until the CLI exits.
func (a *Agent) Path() string {
	p, err := exec.LookPath(a.Binary)
	if err != nil {
		return ""
	}
	if a.Probe == nil {
		return p
	}
	if v, ok := probes.Load(p); ok {
		if !v.(bool) {
			return ""
		}
		return p
	}
	// help text goes to stdout whether or not the program exits cleanly
	out, _ := exec.Command(p, "--help").Output()
	mine := a.Probe(string(out))
	probes.Store(p, mine)
	if !mine {
		return ""
	}
	return p
}

// probes caches Probe answers by executable path.
var probes sync.Map

// Installed reports whether the agent is on PATH.
func (a *Agent) Installed() bool { return a.Path() != "" }

// Command builds the process that runs the agent attached to the current
// terminal, with inherited credentials stripped and proxy settings added:
// the agent's Args come first, then the settings file flag. For agents with
// a SettingsFlag the settings also go into a private temp file passed via
// that flag; cleanup removes it and must be called once the process exits
// (it holds the API key).
func (a *Agent) Command(l Launch) (cmd *exec.Cmd, cleanup func(), err error) {
	if a.NeedsModel && l.Model == "" {
		return nil, nil, fmt.Errorf("agents: %s needs a model", a.Name)
	}
	env := a.Env(l)
	cleanup = func() {}
	var args []string
	if a.Args != nil {
		args = append(args, a.Args(l)...)
	}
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

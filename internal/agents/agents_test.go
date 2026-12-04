package agents

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeCommandEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-other")
	t.Setenv("ANTHROPIC_BASE_URL", "https://elsewhere")
	a := ByID("claude")
	if a == nil {
		t.Fatal("claude not registered")
	}
	cmd, cleanup, err := a.Command(Launch{ProxyURL: "https://cortex.zettaw.ai", APIKey: "ztw_abc", Model: "claude-fable-5-2"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	for _, kv := range cmd.Env {
		if kv == "ANTHROPIC_API_KEY=sk-other" || kv == "ANTHROPIC_BASE_URL=https://elsewhere" {
			t.Fatalf("inherited credential not stripped: %s", kv)
		}
	}
	for _, want := range []string{
		"ANTHROPIC_BASE_URL=https://cortex.zettaw.ai",
		"ANTHROPIC_AUTH_TOKEN=ztw_abc",
		"ANTHROPIC_MODEL=claude-fable-5-2",
	} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestClaudeSettingsFile(t *testing.T) {
	cmd, cleanup, err := ByID("claude").Command(Launch{ProxyURL: "https://p", APIKey: "ztw_k", Model: "glm-5-4", ContextWindow: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	if len(cmd.Args) != 3 || cmd.Args[1] != "--settings" {
		t.Fatalf("args = %v, want claude --settings <file>", cmd.Args)
	}
	path := cmd.Args[2]
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("settings file mode %v, want 0600", fi.Mode().Perm())
	}
	var s struct{ Env map[string]string }
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"ANTHROPIC_BASE_URL":             "https://p",
		"ANTHROPIC_AUTH_TOKEN":           "ztw_k",
		"ANTHROPIC_API_KEY":              "",
		"ANTHROPIC_MODEL":                "glm-5-4",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "glm-5-4",
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS": "1000000",
	} {
		if got, ok := s.Env[k]; !ok || got != want {
			t.Errorf("settings env %s = %q, want %q", k, got, want)
		}
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("cleanup did not remove the settings file")
	}
}

func TestNoModelClearsOverrides(t *testing.T) {
	for _, kv := range ByID("claude").Env(Launch{ProxyURL: "u", APIKey: "k"}) {
		if strings.HasPrefix(kv, "ANTHROPIC_MODEL=") && kv != "ANTHROPIC_MODEL=" {
			t.Fatalf("empty model must blank ANTHROPIC_MODEL, got %s", kv)
		}
		if strings.HasPrefix(kv, "CLAUDE_CODE_MAX_CONTEXT_TOKENS=") && kv != "CLAUDE_CODE_MAX_CONTEXT_TOKENS=" {
			t.Fatalf("unknown window must blank the override, got %s", kv)
		}
	}
}

func TestCodexCommand(t *testing.T) {
	t.Setenv("ZETTAW_API_KEY", "stale")
	a := ByID("codex")
	if a == nil {
		t.Fatal("codex not registered")
	}
	cmd, cleanup, err := a.Command(Launch{ProxyURL: "https://cortex.zettaw.ai/", APIKey: "ztw_abc", Model: "glm-5-4", ContextWindow: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	want := []string{
		"codex", "--model", "glm-5-4",
		"-c", `model_provider="zettaw"`,
		"-c", `model_providers.zettaw.name="zettaw"`,
		"-c", `model_providers.zettaw.base_url="https://cortex.zettaw.ai/v1"`,
		"-c", `model_providers.zettaw.env_key="ZETTAW_API_KEY"`,
		"-c", `model_providers.zettaw.wire_api="responses"`,
		"-c", "model_context_window=1000000",
	}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("args = %q, want %q", cmd.Args, want)
	}
	// the inherited (stripped) value must be the only casualty: exactly one
	// ZETTAW_API_KEY, and it carries the proxy key
	var keys []string
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "ZETTAW_API_KEY=") {
			keys = append(keys, kv)
		}
	}
	if !slices.Equal(keys, []string{"ZETTAW_API_KEY=ztw_abc"}) {
		t.Errorf("env ZETTAW_API_KEY entries = %q, want only the proxy key", keys)
	}
}

func TestNeedsModel(t *testing.T) {
	// no model picked: agents whose own default the proxy doesn't serve refuse
	for _, id := range []string{"codex", "opencode", "goose"} {
		if _, _, err := ByID(id).Command(Launch{ProxyURL: "https://p", APIKey: "ztw_k"}); err == nil {
			t.Errorf("%s launched without a model", id)
		}
	}
	// Claude Code falls back to its default
	cmd, cleanup, err := ByID("claude").Command(Launch{ProxyURL: "https://p", APIKey: "ztw_k"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !slices.Contains(cmd.Env, "ANTHROPIC_MODEL=") {
		t.Error("claude without a model must blank ANTHROPIC_MODEL")
	}
}

func TestGooseCommand(t *testing.T) {
	t.Setenv("GOOSE_PROVIDER", "openai")
	t.Setenv("ANTHROPIC_API_KEY", "sk-other")
	t.Setenv("ANTHROPIC_HOST", "https://elsewhere")
	cmd, cleanup, err := ByID("goose").Command(Launch{ProxyURL: "https://cortex.zettaw.ai/", APIKey: "ztw_abc", Model: "glm-5-4", ContextWindow: 1_000_000, MaxOutputTokens: 131_072})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !slices.Equal(cmd.Args, []string{"goose"}) {
		t.Errorf("args = %q, want goose only", cmd.Args)
	}
	for _, want := range []string{
		"GOOSE_PROVIDER=anthropic",
		"GOOSE_MODEL=glm-5-4",
		"ANTHROPIC_HOST=https://cortex.zettaw.ai",
		"ANTHROPIC_API_KEY=ztw_abc",
		"GOOSE_DISABLE_KEYRING=1",
		"GOOSE_CONTEXT_LIMIT=1000000",
		"GOOSE_MAX_TOKENS=131072",
	} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("env missing %s", want)
		}
	}
	for _, banned := range []string{"GOOSE_PROVIDER=openai", "ANTHROPIC_API_KEY=sk-other", "ANTHROPIC_HOST=https://elsewhere"} {
		if slices.Contains(cmd.Env, banned) {
			t.Errorf("inherited %q not stripped", banned)
		}
	}
}

func TestGooseUnknownLimits(t *testing.T) {
	env := ByID("goose").Env(Launch{ProxyURL: "https://p", APIKey: "ztw_k", Model: "glm-5-4"})
	for _, kv := range env {
		if strings.HasPrefix(kv, "GOOSE_CONTEXT_LIMIT=") || strings.HasPrefix(kv, "GOOSE_MAX_TOKENS=") {
			t.Errorf("unknown limits must be omitted, got %s", kv)
		}
	}
}

func TestOpenCodeCommand(t *testing.T) {
	t.Setenv("ZETTAW_API_KEY", "stale")
	t.Setenv("OPENCODE_CONFIG", "/elsewhere/opencode.json")
	cmd, cleanup, err := ByID("opencode").Command(Launch{ProxyURL: "https://cortex.zettaw.ai/", APIKey: "ztw_abc", Model: "glm-5-4", ContextWindow: 1_000_000, MaxOutputTokens: 131_072})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !slices.Equal(cmd.Args, []string{"opencode", "--standalone"}) {
		t.Errorf("args = %q, want opencode --standalone", cmd.Args)
	}
	if slices.Contains(cmd.Env, "OPENCODE_CONFIG=/elsewhere/opencode.json") {
		t.Error("inherited OPENCODE_CONFIG not stripped")
	}
	for _, want := range []string{"ZETTAW_API_KEY=ztw_abc", "OPENCODE_DISABLE_FREE_MODELS=1"} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("env missing %s", want)
		}
	}
	content := openCodeContent(t, cmd.Env)
	// the key reaches OpenCode through the environment only
	if strings.Contains(content, "ztw_abc") {
		t.Error("config content carries the key itself")
	}
	var cfg struct {
		Provider map[string]struct {
			Options map[string]string `json:"options"`
			Models  map[string]struct {
				Limit   map[string]int    `json:"limit"`
				Options map[string]string `json:"options"`
			} `json:"models"`
		} `json:"provider"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal([]byte(content), &cfg); err != nil {
		t.Fatalf("config content is not JSON: %v\n%s", err, content)
	}
	if cfg.Model != "zettaw/glm-5-4" {
		t.Errorf("model = %q, want zettaw/glm-5-4", cfg.Model)
	}
	route := map[string]string{"baseURL": "https://cortex.zettaw.ai/v1", "apiKey": "{env:ZETTAW_API_KEY}"}
	p := cfg.Provider["zettaw"]
	if !maps.Equal(p.Options, route) {
		t.Errorf("provider options = %v, want %v", p.Options, route)
	}
	// routing repeated on the model, where it beats anything in a user config
	m := p.Models["glm-5-4"]
	if !maps.Equal(m.Options, route) {
		t.Errorf("model options = %v, want %v", m.Options, route)
	}
	if want := map[string]int{"context": 1_000_000, "output": 131_072}; !maps.Equal(m.Limit, want) {
		t.Errorf("model limit = %v, want %v", m.Limit, want)
	}
}

func TestOpenCodeUnknownLimits(t *testing.T) {
	content := openCodeContent(t, ByID("opencode").Env(Launch{ProxyURL: "https://p/", APIKey: "ztw_k", Model: `we"ird`}))
	// unknown limits stay empty, and the base URL keeps a single slash
	for _, want := range []string{`"limit": {}`, `"baseURL":"https://p/v1"`, `"we\"ird": {`} {
		if !strings.Contains(content, want) {
			t.Errorf("config content missing %s:\n%s", want, content)
		}
	}
}

// openCodeContent returns the OPENCODE_CONFIG_CONTENT value of env.
func openCodeContent(t *testing.T, env []string) string {
	t.Helper()
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "OPENCODE_CONFIG_CONTENT="); ok {
			return v
		}
	}
	t.Fatal("env missing OPENCODE_CONFIG_CONTENT")
	return ""
}

func TestGooseProbe(t *testing.T) {
	// Homebrew's `goose` is a database migration tool under the same binary
	// name as the agent; only the agent's help lists its chat commands
	goose := *ByID("goose")
	for name, tc := range map[string]struct {
		bin, help string
		want      bool
	}{
		"agent":    {"probe-agent", "Usage: goose [COMMAND]\n\nCommands:\n  configure   Configure goose settings\n  session     Start or resume interactive chat sessions", true},
		"sql tool": {"probe-sql", "Usage: goose DRIVER DBSTRING [OPTIONS] COMMAND\n\nDrivers:\n    postgres\n    sqlite3", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			// PATH holds only dir, so the script uses absolute commands
			script := "#!/bin/sh\n/bin/cat <<'HELP'\n" + tc.help + "\nHELP\n"
			if err := os.WriteFile(filepath.Join(dir, tc.bin), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			goose.Binary = tc.bin
			if got := goose.Installed(); got != tc.want {
				t.Errorf("Installed() = %v, want %v", got, tc.want)
			}
		})
	}
}

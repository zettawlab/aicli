package agents

import (
	"encoding/json"
	"os"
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

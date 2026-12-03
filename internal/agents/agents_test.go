package agents

import (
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
	cmd := a.Command("https://cortex.zettaw.ai", "ztw_abc", "claude-fable-5-2")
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

func TestNoModelOmitsVar(t *testing.T) {
	for _, kv := range ByID("claude").Env("u", "k", "") {
		if strings.HasPrefix(kv, "ANTHROPIC_MODEL=") {
			t.Fatal("empty model must not set ANTHROPIC_MODEL")
		}
	}
}

package rtk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Captured from rtk 0.42.4.
const (
	gainJSON = `{
  "summary": {
    "total_commands": 24873,
    "total_input": 67985773,
    "total_output": 29303241,
    "total_saved": 38759066,
    "avg_savings_pct": 57.01055425228452,
    "total_time_ms": 55519885,
    "avg_time_ms": 2232
  }
}`
	showOut = `rtk Configuration:

[ok] Hook: /Users/u/.claude/hooks/rtk-rewrite.sh
[ok] RTK.md: /Users/u/.claude/RTK.md (slim mode)
[--] Local (./CLAUDE.md): not found
[--] OpenCode: plugin not found
[--] Cursor hook: not found
`
)

type fakeSys struct {
	bins  map[string]bool
	out   map[string]string // "rtk gain --format json" → output
	fails map[string]bool
	calls []string
}

func (f *fakeSys) rtk(t *testing.T) *Prober {
	home := t.TempDir()
	return &Prober{
		home:   home,
		getenv: func(string) string { return "" },
		lookPath: func(n string) (string, error) {
			if f.bins[n] {
				return "/bin/" + n, nil
			}
			return "", errors.New("not found")
		},
		run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			key := strings.Join(append([]string{name}, args...), " ")
			f.calls = append(f.calls, key)
			if f.fails[key] {
				return []byte(f.out[key]), errors.New("exit status 1")
			}
			return []byte(f.out[key]), nil
		},
	}
}

func TestStatusNotInstalled(t *testing.T) {
	f := &fakeSys{}
	st := f.rtk(t).Status(context.Background())
	if st.Installed() || len(f.calls) != 0 {
		t.Fatalf("got %+v, calls %v", st, f.calls)
	}
}

func TestStatusFull(t *testing.T) {
	f := &fakeSys{bins: map[string]bool{"rtk": true}, out: map[string]string{
		"rtk --version":             "rtk 0.42.4\n",
		"rtk gain -d --format json": gainJSON,
		"rtk init --show":           showOut,
	}}
	r := f.rtk(t)
	if err := os.MkdirAll(filepath.Join(r.home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(r.home, ".codex", "AGENTS.md"), []byte("@/x/.codex/RTK.md\n"), 0o600)
	if st := r.piHook(); st != HookOff {
		t.Errorf("pi hook without the extension = %v, want off", st)
	}
	ext := filepath.Join(r.home, ".pi", "agent", "extensions")
	if err := os.MkdirAll(ext, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ext, "rtk.ts"), nil, 0o600)

	st := r.Status(context.Background())
	if !st.Installed() || st.Version != "0.42.4" || st.Err != "" {
		t.Fatalf("status %+v", st)
	}
	if st.Savings == nil || st.Savings.SavedTokens != 38759066 || st.Savings.Commands != 24873 {
		t.Fatalf("savings %+v", st.Savings)
	}
	want := map[string]HookState{"claude": HookOn, "pi": HookOn, "codex": HookOn, "goose": HookUnsupported}
	for k, v := range want {
		if st.Hooks[k] != v {
			t.Errorf("hook %s = %v, want %v", k, st.Hooks[k], v)
		}
	}
}

func TestStatusForeignBinary(t *testing.T) {
	f := &fakeSys{bins: map[string]bool{"rtk": true}, out: map[string]string{
		"rtk --version": "Rust Type Kit 0.3.1\n",
	}}
	st := f.rtk(t).Status(context.Background())
	if !st.Foreign || st.Installed() {
		t.Fatalf("status %+v", st)
	}
}

func TestStatusUnparseableGainIsSoft(t *testing.T) {
	f := &fakeSys{bins: map[string]bool{"rtk": true}, out: map[string]string{
		"rtk --version":             "rtk 9.0.0",
		"rtk gain -d --format json": "Total saved: lots",
		"rtk init --show":           "",
	}}
	st := f.rtk(t).Status(context.Background())
	if !st.Installed() || st.Savings != nil || st.Err == "" {
		t.Fatalf("status %+v", st)
	}
	if st.Hooks["claude"] != HookUnknown {
		t.Fatalf("claude hook = %v, want unknown", st.Hooks["claude"])
	}
}

const dryRunClaude = `[dry-run] would prompt before patching /Users/u/.claude/settings.json
[dry-run] would patch settings.json: /Users/u/.claude/settings.json

[dry-run] Nothing written.
`

func TestSetupCommand(t *testing.T) {
	if SetupCommand("claude") != "rtk init -g --auto-patch" || SetupCommand("codex") != "rtk init -g --codex" || SetupCommand("pi") != "rtk init -g --agent pi" || SetupCommand("goose") != "" {
		t.Fatal("unexpected setup commands")
	}
}

func TestPlanSetup(t *testing.T) {
	f := &fakeSys{bins: map[string]bool{"rtk": true}, out: map[string]string{
		"rtk init -g --auto-patch --dry-run": dryRunClaude,
		"rtk init -g --codex --dry-run":      "[dry-run] Nothing written.\n",
	}}
	r := f.rtk(t)
	changes, err := r.PlanSetup(context.Background(), "claude")
	if err != nil || len(changes) != 1 || !strings.Contains(changes[0], "settings.json") {
		t.Fatalf("changes %q, err %v", changes, err)
	}
	if _, err := r.PlanSetup(context.Background(), "codex"); !errors.Is(err, ErrNothingToChange) {
		t.Fatalf("no-op setup err = %v", err)
	}
	if _, err := r.PlanSetup(context.Background(), "goose"); err == nil {
		t.Fatal("goose has no integration")
	}
	for _, c := range f.calls {
		if !strings.HasSuffix(c, "--dry-run") {
			t.Fatalf("plan ran a non-dry-run command: %q", c)
		}
	}
}

func TestSetupFailureReportsLastLine(t *testing.T) {
	f := &fakeSys{bins: map[string]bool{"rtk": true},
		out:   map[string]string{"rtk init -g --codex": "working\nerror: AGENTS.md is read-only\n"},
		fails: map[string]bool{"rtk init -g --codex": true}}
	err := f.rtk(t).Setup(context.Background(), "codex")
	if err == nil || !strings.Contains(err.Error(), "AGENTS.md is read-only") {
		t.Fatalf("err = %v", err)
	}
}

func TestGainDailyAndFallback(t *testing.T) {
	daily := `{"summary":{"total_commands":3,"total_input":10,"total_saved":7,"avg_savings_pct":70},
"daily":[{"date":"2026-12-10","commands":1,"saved_tokens":2},{"date":"2026-12-11","commands":2,"saved_tokens":5}]}`
	f := &fakeSys{bins: map[string]bool{"rtk": true}, out: map[string]string{
		"rtk --version": "rtk 1.3.0", "rtk gain -d --format json": daily,
	}}
	st := f.rtk(t).Status(context.Background())
	if st.Savings == nil || len(st.Savings.Daily) != 2 || st.Savings.DailySaved()["2026-12-11"] != 5 {
		t.Fatalf("savings %+v", st.Savings)
	}
	// rtk without -d: falls back to the plain summary
	f = &fakeSys{bins: map[string]bool{"rtk": true},
		out:   map[string]string{"rtk --version": "rtk 0.9.0", "rtk gain --format json": gainJSON},
		fails: map[string]bool{"rtk gain -d --format json": true}}
	st = f.rtk(t).Status(context.Background())
	if st.Savings == nil || st.Savings.Daily != nil || st.Savings.SavedTokens != 38759066 {
		t.Fatalf("fallback savings %+v", st.Savings)
	}
}

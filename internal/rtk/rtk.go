// Package rtk reads the state of rtk (Rust Token Killer), a CLI proxy that
// compresses shell output before it reaches the model, so fewer tokens
// count against the user's package: whether it is installed, its lifetime
// token savings, and which agents are wired to use it.
//
// Probes are read-only and run rtk with a short timeout; they never fail
// hard, an unexpected output format yields "unknown" fields rather than
// errors. Only Setup writes (an agent's global config), and callers must
// show the PlanSetup preview and get confirmation first.
package rtk

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Repo is where users find rtk and its install instructions.
const Repo = "https://github.com/rtk-ai/rtk"

// probeTimeout bounds each read-only rtk invocation.
const probeTimeout = 5 * time.Second

// HookState is whether rtk is wired into one agent.
type HookState int

const (
	HookUnknown     HookState = iota // status could not be determined
	HookOff                          // supported, not configured
	HookOn                           // configured
	HookUnsupported                  // rtk has no integration for this agent
)

// Savings is rtk's lifetime token-savings summary (`rtk gain`).
type Savings struct {
	Commands    int     `json:"total_commands"`
	InputTokens int64   `json:"total_input"`
	SavedTokens int64   `json:"total_saved"`
	AvgPct      float64 `json:"avg_savings_pct"`
	// Daily is the per-day breakdown, oldest first; days without commands
	// are absent. Nil when rtk didn't report it.
	Daily []Day `json:"-"`
}

// Day is one day of savings; Date is "2006-01-02" in local time.
type Day struct {
	Date        string `json:"date"`
	Commands    int    `json:"commands"`
	SavedTokens int64  `json:"saved_tokens"`
}

// DailySaved maps each reported day to its saved tokens.
func (s *Savings) DailySaved() map[string]int64 {
	m := make(map[string]int64, len(s.Daily))
	for _, d := range s.Daily {
		m[d.Date] += d.SavedTokens
	}
	return m
}

// Status is a snapshot of rtk on this machine.
type Status struct {
	// Path is the resolved binary, "" when rtk is not on PATH.
	Path string
	// Version is the reported version ("0.42.4"), "" when unknown.
	Version string
	// Foreign is true when an "rtk" binary exists but is not Rust Token
	// Killer (e.g. Rust Type Kit, which shares the name).
	Foreign bool
	// Savings is nil when stats are unavailable.
	Savings *Savings
	// Hooks maps agent id (as in internal/agents) to its integration state.
	Hooks map[string]HookState
	// Err is the last probe problem, for display; never fatal.
	Err string
}

// Installed reports whether a usable rtk is present.
func (s *Status) Installed() bool { return s != nil && s.Path != "" && !s.Foreign }

// runner executes a command and returns combined output; replaced in tests.
type runner func(ctx context.Context, name string, args ...string) ([]byte, error)

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = nil // never let rtk prompt
	return cmd.CombinedOutput()
}

// Prober reads rtk state. The zero value is not usable; use New.
type Prober struct {
	run      runner
	lookPath func(string) (string, error)
	home     string
	getenv   func(string) string
}

// New returns a Prober backed by the real system.
func New() *Prober {
	home, _ := os.UserHomeDir()
	return &Prober{run: execRunner, lookPath: exec.LookPath, home: home, getenv: os.Getenv}
}

// Status probes rtk: presence, version, savings and per-agent hooks.
func (r *Prober) Status(ctx context.Context) *Status {
	st := &Status{Hooks: map[string]HookState{
		"claude": HookUnknown, "codex": HookUnknown,
		"pi": HookUnknown, "goose": HookUnsupported,
	}}
	path, err := r.lookPath("rtk")
	if err != nil {
		return st
	}
	st.Path = path

	out, err := r.probe(ctx, "--version")
	if err != nil {
		st.Err = "rtk --version failed"
		return st
	}
	v, ok := parseVersion(out)
	if !ok {
		st.Foreign = true
		return st
	}
	st.Version = v

	// -d adds the daily breakdown; older rtk without it gets the summary
	out, err = r.probe(ctx, "gain", "-d", "--format", "json")
	if err != nil {
		out, err = r.probe(ctx, "gain", "--format", "json")
	}
	if err != nil {
		// Rust Type Kit answers --version with its own name, but a
		// Token Killer old enough to lack `gain` is also unusable here
		st.Err = "rtk gain failed — upgrade rtk"
	} else if s, err := parseGain(out); err != nil {
		st.Err = "unrecognized rtk gain output"
	} else {
		st.Savings = s
	}

	if out, err := r.probe(ctx, "init", "--show"); err == nil {
		applyShow(out, st.Hooks)
	}
	st.Hooks["codex"] = r.codexHook()
	st.Hooks["pi"] = r.piHook()
	return st
}

func (r *Prober) probe(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return r.run(ctx, "rtk", args...)
}

// parseVersion accepts "rtk 0.42.4"; anything else is a different tool.
func parseVersion(out []byte) (string, bool) {
	f := strings.Fields(string(out))
	if len(f) < 2 || f[0] != "rtk" || !strings.ContainsAny(f[1], "0123456789") {
		return "", false
	}
	return f[1], true
}

func parseGain(out []byte) (*Savings, error) {
	// rtk may print notices before the JSON document
	if i := bytes.IndexByte(out, '{'); i > 0 {
		out = out[i:]
	}
	var doc struct {
		Summary *Savings `json:"summary"`
		Daily   []Day    `json:"daily"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	if doc.Summary == nil {
		return nil, errors.New("no summary")
	}
	doc.Summary.Daily = doc.Daily
	return doc.Summary, nil
}

// applyShow reads the `rtk init --show` line "[ok] Hook: …", which is
// Claude Code's.
func applyShow(out []byte, hooks map[string]HookState) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "[") {
			continue
		}
		end := strings.IndexByte(line, ']')
		if end < 0 {
			continue
		}
		state := HookOff
		if line[1:end] == "ok" {
			state = HookOn
		}
		label, _, _ := strings.Cut(strings.TrimSpace(line[end+1:]), ":")
		if strings.EqualFold(strings.TrimSpace(label), "hook") {
			hooks["claude"] = state
		}
	}
}

// codexHome is Codex's config dir: $CODEX_HOME, else ~/.codex.
func (r *Prober) codexHome() string {
	if h := r.getenv("CODEX_HOME"); h != "" {
		return h
	}
	return filepath.Join(r.home, ".codex")
}

// codexHook checks whether Codex's global AGENTS.md references RTK.md,
// which is what `rtk init -g --codex` adds (`--show` does not report it).
func (r *Prober) codexHook() HookState {
	data, err := os.ReadFile(filepath.Join(r.codexHome(), "AGENTS.md"))
	if err != nil {
		if os.IsNotExist(err) {
			return HookOff
		}
		return HookUnknown
	}
	if bytes.Contains(data, []byte("RTK.md")) {
		return HookOn
	}
	return HookOff
}

// piHook checks for the extension `rtk init -g --agent pi` installs in Pi's
// config dir, $PI_CODING_AGENT_DIR or else ~/.pi/agent (`--show` does not
// report it).
func (r *Prober) piHook() HookState {
	dir := r.getenv("PI_CODING_AGENT_DIR")
	if dir == "" {
		dir = filepath.Join(r.home, ".pi", "agent")
	}
	if _, err := os.Stat(filepath.Join(dir, "extensions", "rtk.ts")); err != nil {
		if os.IsNotExist(err) {
			return HookOff
		}
		return HookUnknown
	}
	return HookOn
}

// setupArgs are the `rtk init` arguments that wire rtk into an agent:
// global config, no interactive prompts (the TUI previews and confirms
// instead).
func setupArgs(agentID string) []string {
	switch agentID {
	case "claude":
		return []string{"init", "-g", "--auto-patch"}
	case "pi":
		return []string{"init", "-g", "--agent", "pi"}
	case "codex":
		return []string{"init", "-g", "--codex"}
	}
	return nil
}

// SetupCommand is the command Setup runs for an agent, for display; ""
// when rtk has no integration for it.
func SetupCommand(agentID string) string {
	args := setupArgs(agentID)
	if args == nil {
		return ""
	}
	return "rtk " + strings.Join(args, " ")
}

// ErrNothingToChange means rtk is already set up for the agent.
var ErrNothingToChange = errors.New("rtk: already set up, nothing to change")

// PlanSetup previews Setup with --dry-run and returns the changes rtk would
// make, one per line, so the user can confirm before anything is written.
func (r *Prober) PlanSetup(ctx context.Context, agentID string) ([]string, error) {
	args := setupArgs(agentID)
	if args == nil {
		return nil, fmt.Errorf("rtk has no integration for %s", agentID)
	}
	out, err := r.probe(ctx, append(args, "--dry-run")...)
	if err != nil {
		return nil, fmt.Errorf("rtk dry run: %s", lastLine(out, err))
	}
	var changes []string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "[dry-run] ")
		if !ok || rest == "Nothing written." || strings.HasPrefix(rest, "content") ||
			strings.HasPrefix(rest, "would prompt") {
			continue
		}
		changes = append(changes, rest)
	}
	if len(changes) == 0 {
		return nil, ErrNothingToChange
	}
	return changes, nil
}

// Setup wires rtk into an agent by writing its global config. Only call
// after the user confirmed the PlanSetup preview.
func (r *Prober) Setup(ctx context.Context, agentID string) error {
	args := setupArgs(agentID)
	if args == nil {
		return fmt.Errorf("rtk has no integration for %s", agentID)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if out, err := r.run(ctx, "rtk", args...); err != nil {
		return fmt.Errorf("rtk init: %s", lastLine(out, err))
	}
	return nil
}

// lastLine is the final non-empty output line, else the error text.
func lastLine(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

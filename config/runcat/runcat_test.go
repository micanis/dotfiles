package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testBinary = "/nix/store/abc123-runcat-metrics-0.1.0/bin/runcat-metrics"

var timestamp = regexp.MustCompile(`"lastUpdatedDate": "\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"`)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return timestamp.ReplaceAllString(string(data), `"lastUpdatedDate": "T"`)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runInstallIn(t *testing.T, home string) string {
	t.Helper()
	var out bytes.Buffer
	if err := install(home, testBinary, &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestInstallFreshHome(t *testing.T) {
	home := t.TempDir()
	if got := runInstallIn(t, home); got != "RunCat sources installed.\n" {
		t.Fatalf("output = %q", got)
	}
	wantSettings := `{
  "statusLine": {
    "type": "command",
    "command": "` + testBinary + ` claude-status"
  }
}
`
	if got := readFile(t, filepath.Join(home, ".claude/settings.json")); got != wantSettings {
		t.Fatalf("settings.json =\n%s", got)
	}
	codexHome := filepath.Join(home, ".codex")
	wantHooks := `{
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "CODEX_HOME=` + codexHome + ` RUNCAT_CODEX_TITLE='Codex (current login)' ` + testBinary + ` codex-hook",
            "timeout": 5
          }
        ]
      }
    ]
  }
}
`
	if got := readFile(t, filepath.Join(codexHome, "hooks.json")); got != wantHooks {
		t.Fatalf("hooks.json =\n%s", got)
	}
	wantPlaceholder := `{
  "title": "Codex (current login)",
  "symbol": "camera.aperture",
  "metrics": [
    {
      "title": "Status",
      "formattedValue": "Waiting for a session"
    }
  ],
  "lastUpdatedDate": "T"
}
`
	if got := readFile(t, filepath.Join(codexHome, "runcat-usage.json")); got != wantPlaceholder {
		t.Fatalf("placeholder =\n%s", got)
	}
	if !strings.Contains(readFile(t, filepath.Join(home, ".claude/runcat-usage.json")), `"symbol": "staroflife"`) {
		t.Fatal("Claude placeholder missing")
	}
}

func TestInstallIsIdempotentAndKeepsOtherSettings(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".claude/settings.json")
	hooks := filepath.Join(home, ".codex/hooks.json")
	writeFile(t, settings, `{"zeta": 1.50, "model": "opus", "nested": {"b": [], "a": "日本語 <&>"}}`)
	writeFile(t, hooks, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "notify"}]}], "Start": []}}`)
	runInstallIn(t, home)
	first := readFile(t, settings) + readFile(t, hooks)
	runInstallIn(t, home)
	if second := readFile(t, settings) + readFile(t, hooks); second != first {
		t.Fatalf("second install changed files:\n%s\n---\n%s", first, second)
	}
	wantSettings := `{
  "zeta": 1.5,
  "model": "opus",
  "nested": {
    "b": [],
    "a": "日本語 <&>"
  },
  "statusLine": {
    "type": "command",
    "command": "` + testBinary + ` claude-status"
  }
}
`
	if got := readFile(t, settings); got != wantSettings {
		t.Fatalf("settings.json =\n%s", got)
	}
	got := readFile(t, hooks)
	if strings.Count(got, "codex-hook") != 1 || !strings.Contains(got, `"command": "notify"`) || !strings.Contains(got, `"Start": []`) {
		t.Fatalf("hooks.json =\n%s", got)
	}
}

func TestInstallLeavesForeignStatusLine(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".claude/settings.json")
	original := `{"statusLine": {"type": "command", "command": "starship"}}`
	writeFile(t, settings, original)
	got := runInstallIn(t, home)
	if got != "Claude statusLine already exists; left unchanged.\nRunCat sources installed.\n" {
		t.Fatalf("output = %q", got)
	}
	if data, _ := os.ReadFile(settings); string(data) != original {
		t.Fatalf("settings.json rewritten: %s", data)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude/runcat-usage.json")); err == nil {
		t.Fatal("placeholder written for foreign statusLine")
	}
}

func TestInstallMigratesPreviousCommands(t *testing.T) {
	for name, claude := range map[string]string{
		"python store":    "/usr/bin/python3 /nix/store/is3s45-runcat/claude-status.py",
		"python checkout": "/usr/bin/python3 HOME/.local/share/dotfiles/config/runcat/claude-status.py",
		"go store":        "/nix/store/old999-runcat-metrics-0.0.1/bin/runcat-metrics claude-status",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			codexHome := filepath.Join(home, ".codex")
			claude = strings.Replace(claude, "HOME", home, 1)
			writeFile(t, filepath.Join(home, ".claude/settings.json"), `{"statusLine": {"type": "command", "command": "`+claude+`"}}`)
			codex := map[string]string{
				"python store":    "CODEX_HOME=" + codexHome + " RUNCAT_CODEX_TITLE='Codex (current login)' /usr/bin/python3 /nix/store/is3s45-runcat/codex-hook.py",
				"python checkout": "CODEX_HOME=" + codexHome + " RUNCAT_CODEX_TITLE='Codex (current login)' /usr/bin/python3 " + home + "/.local/share/dotfiles/config/runcat/codex-hook.py",
				"go store":        "CODEX_HOME=" + codexHome + " RUNCAT_CODEX_TITLE='Codex (current login)' /nix/store/old999-runcat-metrics-0.0.1/bin/runcat-metrics codex-hook",
			}[name]
			writeFile(t, filepath.Join(codexHome, "hooks.json"), `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "`+codex+`", "timeout": 5}]}]}}`)
			if got := runInstallIn(t, home); got != "RunCat sources installed.\n" {
				t.Fatalf("output = %q", got)
			}
			settings := readFile(t, filepath.Join(home, ".claude/settings.json"))
			if !strings.Contains(settings, testBinary+" claude-status") || strings.Contains(settings, claude) {
				t.Fatalf("settings.json =\n%s", settings)
			}
			hooks := readFile(t, filepath.Join(codexHome, "hooks.json"))
			if strings.Count(hooks, `"command": "`) != 1 || !strings.Contains(hooks, testBinary+" codex-hook") {
				t.Fatalf("hooks.json =\n%s", hooks)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "''",
		"/nix/store/a-b/bin/x":  "/nix/store/a-b/bin/x",
		"Codex (current login)": "'Codex (current login)'",
		"it's":                  `'it'"'"'s'`,
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClaudeStatus(t *testing.T) {
	out := filepath.Join(t.TempDir(), "nested/runcat-usage.json")
	input := `{"model": {"display_name": "Opus"}, "rate_limits": {"five_hour": {"used_percentage": 42.5}, "seven_day": {"used_percentage": 120}}}`
	model, err := claudeStatus(strings.NewReader(input), out)
	if err != nil || model != "Opus" {
		t.Fatalf("model = %q, err = %v", model, err)
	}
	want := `{"title": "Claude Code (NPO)", "symbol": "staroflife", "metrics": [{"title": "Model", "formattedValue": "Opus"}, ` +
		`{"title": "5h", "formattedValue": "42.5%", "normalizedValue": 0.425}, {"title": "7d", "formattedValue": "100%", "normalizedValue": 1.0}], ` +
		`"lastUpdatedDate": "T", "metricsBarValue": "42.5%"}`
	if got := readFile(t, out); got != want {
		t.Fatalf("snapshot =\n%s", got)
	}
}

func TestClaudeStatusDefaults(t *testing.T) {
	out := filepath.Join(t.TempDir(), "runcat-usage.json")
	// Booleans are not percentages, and an empty model falls back to the default name.
	model, err := claudeStatus(strings.NewReader(`{"model": {"display_name": ""}, "rate_limits": {"five_hour": {"used_percentage": true}}}`), out)
	if err != nil || model != "Claude Code" {
		t.Fatalf("model = %q, err = %v", model, err)
	}
	want := `{"title": "Claude Code (NPO)", "symbol": "staroflife", "metrics": [{"title": "Model", "formattedValue": "Claude Code"}], "lastUpdatedDate": "T"}`
	if got := readFile(t, out); got != want {
		t.Fatalf("snapshot =\n%s", got)
	}
	if _, err := claudeStatus(strings.NewReader(`not json`), out); err == nil {
		t.Fatal("invalid input accepted")
	}
}

func TestRunClaudeStatusExitCodes(t *testing.T) {
	t.Setenv("RUNCAT_OUT_FILE", filepath.Join(t.TempDir(), "out.json"))
	var stdout, stderr bytes.Buffer
	if code := runClaudeStatus(strings.NewReader(`{}`), &stdout, &stderr); code != 0 || stdout.String() != "Claude Code\n" {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
	stdout.Reset()
	if code := runClaudeStatus(strings.NewReader(`[]`), &stdout, &stderr); code != 1 || stdout.Len() != 0 {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
}

const transcript = `{"payload": {"type": "message"}}
not json
{"payload": {"type": "token_count", "info": {"last_token_usage": {"total_tokens": 1}}}}
{"payload": {"type": "token_count", "info": {"last_token_usage": {"total_tokens": 50000}, "model_context_window": 200000}, "rate_limits": {"primary": {"window_minutes": 300, "used_percent": 12.345}, "secondary": {"window_minutes": 10080, "used_percent": 3}}}}
`

func TestCodexHook(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	writeFile(t, path, transcript)
	cfg := codexConfig{out: filepath.Join(dir, "runcat-usage.json"), title: "Codex (test)"}
	input := `{"model": " gpt-5 ", "transcript_path": "` + path + `"}`
	if err := codexHook(strings.NewReader(input), cfg); err != nil {
		t.Fatal(err)
	}
	want := `{"title": "Codex (test)", "symbol": "camera.aperture", "metrics": [{"title": "Model", "formattedValue": "gpt-5"}, ` +
		`{"title": "Context", "formattedValue": "25%", "normalizedValue": 0.25}, ` +
		`{"title": "5h", "formattedValue": "12.3%", "normalizedValue": 0.1235}, ` +
		`{"title": "7d", "formattedValue": "3%", "normalizedValue": 0.03}], "lastUpdatedDate": "T", "metricsBarValue": "12.3%"}`
	if got := readFile(t, cfg.out); got != want {
		t.Fatalf("snapshot =\n%s", got)
	}
}

func TestCodexHookKeepsSnapshotWithoutRateLimits(t *testing.T) {
	dir := t.TempDir()
	cfg := codexConfig{out: filepath.Join(dir, "runcat-usage.json"), title: "Codex"}
	// Without a snapshot, a model-only snapshot is written.
	if err := codexHook(strings.NewReader(`{"model": 5}`), cfg); err != nil {
		t.Fatal(err)
	}
	want := `{"title": "Codex", "symbol": "camera.aperture", "metrics": [{"title": "Model", "formattedValue": "Codex"}], "lastUpdatedDate": "T"}`
	if got := readFile(t, cfg.out); got != want {
		t.Fatalf("snapshot =\n%s", got)
	}
	writeFile(t, cfg.out, "previous")
	if err := codexHook(strings.NewReader(`{"transcript_path": "/nonexistent"}`), cfg); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, cfg.out); got != "previous" {
		t.Fatalf("snapshot replaced: %s", got)
	}
}

func TestRunCodexHookAlwaysAnswers(t *testing.T) {
	t.Setenv("RUNCAT_OUT_FILE", filepath.Join(t.TempDir(), "out.json"))
	var stdout, stderr bytes.Buffer
	if code := runCodexHook(strings.NewReader(`not json`), &stdout, &stderr); code != 0 || stdout.String() != "{}\n" {
		t.Fatalf("code = %d, stdout = %q", code, stdout.String())
	}
	if !strings.HasPrefix(stderr.String(), "RunCat Codex hook: ") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestWindowTitle(t *testing.T) {
	for in, want := range map[string]string{"300": "5h", "10080": "7d", "45": "45m", "2880.0": "2d", "90": "90m", `"x"`: ""} {
		v, err := decodeJSON(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if got := windowTitle(v); got != want {
			t.Errorf("windowTitle(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestPyFormatting(t *testing.T) {
	for in, want := range map[float64]string{1: "1.0", 0.425: "0.425", 0.00001: "1e-05", 0: "0.0", 1e16: "1e+16"} {
		if got := pyRepr(in); got != want {
			t.Errorf("pyRepr(%v) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[float64]string{42: "42", 42.5: "42.5", 12.3456789: "12.3457", 0.00001: "1e-05"} {
		if got := pyG(in); got != want {
			t.Errorf("pyG(%v) = %q, want %q", in, got, want)
		}
	}
}

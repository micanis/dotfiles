// Exercise nix-update in an isolated repository with mocked external commands.
//
// Run with: cd tests && go test ./...
// (without Go installed: nix shell nixpkgs#go nixpkgs#nushell -c go test ./...)
// Requires Nushell on PATH (skipped otherwise); never activates the real Home
// Manager configuration.
package tests

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const testHash = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// Each call is logged as one line of arguments, each followed by the ASCII
// unit separator (\037), so arguments containing spaces stay intact.
const mockNix = `#!/bin/sh
{ for arg in "$@"; do printf '%s\037' "$arg"; done; printf '\n'; } >> "$TEST_CALLS"
mode=${TEST_MODE:-success}
has_arg() {
  wanted=$1; shift
  for arg in "$@"; do [ "$arg" = "$wanted" ] && return 0; done
  return 1
}
if [ "$1" = flake ] && [ "$2" = update ]; then
  if [ "$mode" = update_failure ]; then echo "update failed" >&2; exit 1; fi
elif has_arg eval "$@"; then
  if [ "$mode" = eval_failure ]; then echo "evaluation failed" >&2; exit 1; fi
  printf '%s\n' "${TEST_VERSION:-0.165.0}"
elif has_arg prefetch-file "$@"; then
  if [ "$mode" = download_failure ]; then echo "download failed" >&2; exit 1; fi
  if [ "$mode" = invalid_hash ]; then hash=bad; else hash=$TEST_HASH; fi
  printf '{"hash": "%s"}\n' "$hash"
else
  echo "Unexpected nix command: $*" >&2
  exit 1
fi
`

type fixture struct {
	t        *testing.T
	root     string
	manifest string
	before   string
	bin      string
	funcs    string
	nu       string
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func writeFile(t *testing.T, path, contents string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	f := &fixture{
		t:        t,
		root:     root,
		manifest: filepath.Join(root, "packages/codex-binary/source.json"),
		bin:      filepath.Join(root, "bin"),
		funcs:    filepath.Join(root, "functions.nu"),
	}

	before, err := os.ReadFile(filepath.Join(repo, "packages/codex-binary/source.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.before = string(before)
	writeFile(t, f.manifest, f.before, 0o644)

	applied := "#!/bin/sh\ntouch " + shellQuote(filepath.Join(root, "applied")) + "\n"
	for name, contents := range map[string]string{
		"nix": mockNix,
		"gh":  "#!/bin/sh\nexit 1\n",
		"git": "#!/bin/sh\nexit 0\n",
		// nix-apply runs `sudo nixos-rebuild switch` on NixOS; record it as an
		// activation instead of touching the real system.
		"sudo": applied,
	} {
		writeFile(t, filepath.Join(f.bin, name), contents, 0o755)
	}
	for _, name := range []string{"darwin.sh", "linux.sh"} {
		writeFile(t, filepath.Join(root, "bootstrap", name), applied, 0o755)
	}

	functions, err := os.ReadFile(filepath.Join(repo, "config/nushell/scripts/functions.nu"))
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.ReplaceAll(string(functions), "cd ~/.local/share/dotfiles", "cd '"+root+"'")
	writeFile(t, f.funcs, patched, 0o644)

	nu, err := exec.LookPath("nu")
	if err != nil {
		t.Skip("Nushell is required")
	}
	f.nu = nu
	return f
}

type result struct {
	code   int
	stdout string
	stderr string
}

func (f *fixture) runUpdate(mode, version string) result {
	f.t.Helper()
	cmd := exec.Command(f.nu, "--no-config-file", "-c", "source '"+f.funcs+"'; nix-update linux-gui")
	cmd.Dir = f.root
	overrides := map[string]string{
		"PATH":         f.bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TEST_HASH":    testHash,
		"TEST_MODE":    mode,
		"TEST_VERSION": version,
		"TEST_CALLS":   filepath.Join(f.root, "calls.log"),
	}
	for _, kv := range os.Environ() {
		if _, ok := overrides[strings.SplitN(kv, "=", 2)[0]]; !ok {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for k, v := range overrides {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			f.t.Fatalf("running nu: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return result{code, stdout.String(), stderr.String()}
}

func (f *fixture) calls() [][]string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, "calls.log"))
	if err != nil {
		f.t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		calls = append(calls, strings.Split(strings.TrimSuffix(line, "\037"), "\037"))
	}
	return calls
}

func (f *fixture) prefetched() bool {
	for _, args := range f.calls() {
		for _, arg := range args {
			if arg == "prefetch-file" {
				return true
			}
		}
	}
	return false
}

func (f *fixture) manifestText() string {
	f.t.Helper()
	data, err := os.ReadFile(f.manifest)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func (f *fixture) applied() bool {
	_, err := os.Stat(filepath.Join(f.root, "applied"))
	return err == nil
}

func TestSuccessUpdatesPinAndApplies(t *testing.T) {
	f := newFixture(t)
	r := f.runUpdate("success", "0.165.0")
	if r.code != 0 {
		t.Fatalf("exit code %d, stderr:\n%s", r.code, r.stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(f.manifestText()), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": "0.165.0", "hashes": map[string]any{"x86_64-linux": testHash, "aarch64-linux": testHash}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("manifest = %v, want %v", got, want)
	}
	if !f.applied() {
		t.Error("configuration was not applied")
	}
	for _, target := range []string{"x86_64-unknown-linux-musl", "aarch64-unknown-linux-musl"} {
		downloaded := false
		for _, args := range f.calls() {
			if strings.HasSuffix(args[len(args)-1], "rust-v0.165.0/codex-package-"+target+".tar.gz") {
				downloaded = true
			}
		}
		if !downloaded {
			t.Errorf("official %s archive for 0.165.0 was not prefetched", target)
		}
	}
	if tmp, _ := filepath.Glob(filepath.Join(filepath.Dir(f.manifest), "*.tmp")); len(tmp) != 0 {
		t.Errorf("temporary files left behind: %v", tmp)
	}
}

func TestUnchangedVersionReusesPinWithoutDownload(t *testing.T) {
	f := newFixture(t)
	var current struct{ Version string }
	if err := json.Unmarshal([]byte(f.before), &current); err != nil {
		t.Fatal(err)
	}
	r := f.runUpdate("success", current.Version)
	if r.code != 0 {
		t.Fatalf("exit code %d, stderr:\n%s", r.code, r.stderr)
	}
	if f.manifestText() != f.before {
		t.Error("manifest changed")
	}
	if f.prefetched() {
		t.Error("archive was downloaded")
	}
	if !f.applied() {
		t.Error("configuration was not applied")
	}
}

func TestFailuresPreservePinAndSkipActivation(t *testing.T) {
	for _, mode := range []string{"update_failure", "eval_failure", "download_failure", "invalid_hash"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			r := f.runUpdate(mode, "0.165.0")
			if r.code == 0 {
				t.Fatalf("exit code 0, stdout:\n%s", r.stdout)
			}
			if f.manifestText() != f.before {
				t.Error("manifest changed")
			}
			if f.applied() {
				t.Error("configuration was applied")
			}
		})
	}
}

func TestInvalidVersionStopsBeforeDownload(t *testing.T) {
	f := newFixture(t)
	r := f.runUpdate("success", "not-a-version")
	if r.code == 0 {
		t.Fatal("exit code 0")
	}
	if f.manifestText() != f.before {
		t.Error("manifest changed")
	}
	if f.prefetched() {
		t.Error("archive was downloaded")
	}
	if f.applied() {
		t.Error("configuration was applied")
	}
}

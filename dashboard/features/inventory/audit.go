package inventory

// Read-only comparison of declared installations.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const baselineUnavailable = "比較元を取得できませんでした。初回コミットや過去の構成を評価できない場合は比較を省略します。"

// key turns a tuple of JSON values into a comparable string.
func key(values ...any) string {
	data, err := Encode(values, false)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func identity(item object) string {
	if path := str(item["storePath"]); path != "" {
		return key("Nix", path)
	}
	return key(item["manager"], item["provider"], item["version"], item["name"])
}

// set returns the sorted distinct tuples of fields across items.
func set(items []any, fields ...string) []string {
	var result []string
	for _, entry := range items {
		item := dict(entry)
		values := make([]any, len(fields))
		for i, field := range fields {
			values[i] = item[field]
		}
		result = append(result, key(values...))
	}
	slices.Sort(result)
	return slices.Compact(result)
}

func sortedKeys(maps ...object) []string {
	var result []string
	for _, m := range maps {
		for name := range m {
			result = append(result, name)
		}
	}
	slices.Sort(result)
	return slices.Compact(result)
}

// Analyze records changes since previous (nil when unavailable) and same-name
// duplicates in current, which it updates and returns.
func Analyze(current, previous object, reason string) object {
	old, new := object{}, object{}
	if previous != nil {
		for _, pkg := range list(previous["packages"]) {
			old[str(dict(pkg)["id"])] = pkg
		}
	}
	for _, pkg := range list(current["packages"]) {
		new[str(dict(pkg)["id"])] = pkg
	}
	changes, removed := []any{}, []any{}
	duplicates := 0
	for _, entry := range list(current["packages"]) {
		pkg := dict(entry)
		audit := object{"changes": object{}, "duplicates": object{}}
		pkg["audit"] = audit
		for profile, items := range dict(pkg["installations"]) {
			identities := map[string]bool{}
			for _, item := range list(items) {
				identities[identity(dict(item))] = true
			}
			if len(identities) > 1 {
				dict(audit["duplicates"])[profile] = true
				duplicates++
			}
		}
	}
	if previous != nil {
		for _, id := range sortedKeys(old, new) {
			before := dict(dict(old[id])["installations"])
			after := dict(dict(new[id])["installations"])
			deleted := object{}
			for _, profile := range sortedKeys(before, after) {
				a, b := list(before[profile]), list(after[profile])
				if a == nil {
					a = []any{}
				}
				if b == nil {
					b = []any{}
				}
				if slices.Equal(set(a, "provider", "manager", "version", "scope"), set(b, "provider", "manager", "version", "scope")) {
					continue
				}
				var kinds []any
				switch {
				case len(a) == 0:
					kinds = []any{"added"}
				case len(b) == 0:
					kinds = []any{"removed"}
					deleted[profile] = DeepCopy(a)
				default:
					if !slices.Equal(set(a, "provider", "manager"), set(b, "provider", "manager")) {
						kinds = append(kinds, "source-changed")
					}
					if !slices.Equal(set(a, "version"), set(b, "version")) {
						kinds = append(kinds, "version-changed")
					}
					if !slices.Equal(set(a, "scope"), set(b, "scope")) {
						kinds = append(kinds, "scope-changed")
					}
					if len(kinds) == 0 {
						kinds = append(kinds, "configuration-changed")
					}
				}
				changes = append(changes, object{"packageId": id, "profile": profile, "kinds": kinds, "before": a, "after": b})
				if len(b) > 0 {
					dict(dict(dict(new[id])["audit"])["changes"])[profile] = kinds
				}
			}
			if len(deleted) > 0 {
				pkg := DeepCopy(dict(old[id]))
				pkg["installations"] = deleted
				removedChanges := object{}
				for profile := range deleted {
					removedChanges[profile] = []any{"removed"}
				}
				pkg["audit"] = object{"changes": removedChanges, "duplicates": object{}}
				removed = append(removed, pkg)
			}
		}
	}
	baseline := object{"available": previous != nil, "revision": nil, "reason": nil}
	if previous != nil {
		baseline["revision"] = previous["revision"]
	}
	if reason != "" {
		baseline["reason"] = reason
	}
	current["analysis"] = object{"baseline": baseline, "changes": changes, "removedPackages": removed, "duplicateCount": duplicates}
	return current
}

type commandError struct {
	err    error
	stderr string
}

func (e *commandError) Error() string { return e.err.Error() }

func command(name string, args []string, input string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, name, args...)
	process.Env = env
	process.Stdin = strings.NewReader(input)
	var stdout, stderr strings.Builder
	process.Stdout, process.Stderr = &stdout, &stderr
	if err := process.Run(); err != nil {
		return "", &commandError{err, stderr.String()}
	}
	return stdout.String(), nil
}

// Baseline evaluates the comparison commit with the current exporter, cached
// under tools by commit and exporter hash. feature holds export.nix.
func Baseline(repo, feature, tools string, current object) (object, string) {
	ref := os.Getenv("DASHBOARD_BASE_REF")
	if ref == "" {
		ref = "HEAD^"
		if current["dirty"] == true {
			ref = "HEAD"
		}
	}
	data, err := baseline(repo, feature, tools, ref, current)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Baseline unavailable (%s): %v\n", ref, err)
		var failed *commandError
		if errors.As(err, &failed) {
			stderr := failed.stderr
			if len(stderr) > 5000 {
				stderr = stderr[len(stderr)-5000:]
			}
			fmt.Fprintln(os.Stderr, stderr)
		}
		return nil, baselineUnavailable
	}
	return data, ""
}

func baseline(repo, feature, tools, ref string, current object) (object, error) {
	env := os.Environ()
	output, err := command("git", []string{"-C", repo, "rev-parse", "--verify", "--end-of-options", ref + "^{commit}"}, "", env)
	if err != nil {
		return nil, err
	}
	revision := strings.TrimSpace(output)
	digest := sha256.New()
	for _, name := range []string{"export.nix", "selection.nix", "normalize.jq"} {
		content, err := os.ReadFile(filepath.Join(feature, name))
		if err != nil {
			return nil, err
		}
		digest.Write(content)
	}
	digest.Write([]byte(os.Getenv("USER")))
	cache := filepath.Join(tools, "baselines", revision+"-"+hex.EncodeToString(digest.Sum(nil))[:16]+".json")
	if _, err := os.Stat(cache); err == nil {
		return ReadJSON(cache)
	}

	directory, err := os.MkdirTemp("", "dotfiles-baseline-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	// Nix rejects store sources reached through a symlink, such as macOS /var.
	if directory, err = filepath.EvalSymlinks(directory); err != nil {
		return nil, err
	}
	archive := filepath.Join(directory, "source.tar")
	source := filepath.Join(directory, "source")
	if _, err := command("git", []string{"-C", repo, "archive", "--format=tar", "-o", archive, revision}, "", env); err != nil {
		return nil, err
	}
	if err := os.Mkdir(source, 0o755); err != nil {
		return nil, err
	}
	if _, err := command("tar", []string{"-xf", archive, "-C", source}, "", env); err != nil {
		return nil, err
	}
	raw, err := command("nix", []string{"eval", "--impure", "--json", "--file", filepath.Join(feature, "export.nix"),
		"--apply", `export: export { repo = builtins.getEnv "DASHBOARD_REPO"; }`}, "", append(env, "DASHBOARD_REPO="+source))
	if err != nil {
		return nil, err
	}
	normalized, err := command("jq", []string{"--arg", "revision", revision, "--arg", "branch", ref,
		"--arg", "generatedAt", str(current["generatedAt"]), "--argjson", "dirty", "false",
		"-f", filepath.Join(feature, "normalize.jq")}, raw, env)
	if err != nil {
		return nil, err
	}
	var data object
	if err := Decode([]byte(normalized), &data); err != nil {
		return nil, err
	}
	for _, item := range installations(data) {
		status := "unsupported"
		if item["manager"] == "Nix" {
			status = "unavailable"
		}
		item["size"] = Unavailable(status, nil)
	}
	if err := WriteJSON(cache, data, false); err != nil {
		return nil, err
	}
	return data, nil
}

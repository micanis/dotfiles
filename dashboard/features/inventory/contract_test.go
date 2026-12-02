package inventory

// Exercise the inventory contract independently of Nix package evaluation.

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var profileEntries = [][2]string{
	{"darwin", "hosts/darwin/default.nix"},
	{"linux-gui", "hosts/linux-gui/home.nix"},
	{"linux-headless", "hosts/linux-headless/home.nix"},
	{"nixos", "hosts/nixos/configuration.nix"},
}

func rawFixture() []any {
	pkg := object{
		"name": "Example", "version": "1.0", "description": "Fixture",
		"provider": "nixpkgs", "manager": "Nix", "scope": "user",
		"entry":           profileEntries[0][1],
		"declarations":    []any{"modules/home/common/packages.nix"},
		"declarationKind": "definition",
		"selection": object{"kind": "selected", "reason": "package-list",
			"evidence": []any{object{"option": "home.packages", "file": "modules/home/common/packages.nix"}}},
		"storePath": "/nix/store/00000000000000000000000000000000-fixture",
		"size":      object{"status": "unavailable", "narBytes": nil, "closureBytes": nil, "source": nil, "checkedAt": "2026-12-01T00:00:00Z"},
	}
	var raw []any
	for _, profile := range profileEntries {
		raw = append(raw, object{"id": profile[0], "label": profile[0], "subtitle": "Fixture",
			"platform": "test-platform", "entry": profile[1], "packages": []any{DeepCopy(pkg)}})
	}
	return raw
}

func normalize(t *testing.T, raw []any) object {
	t.Helper()
	input, err := Encode(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	jq := exec.Command("jq", "--arg", "revision", strings.Repeat("a", 40), "--arg", "branch", "test",
		"--argjson", "dirty", "false", "--arg", "generatedAt", "2026-12-01T00:00:00Z", "-f", "normalize.jq")
	jq.Stdin = strings.NewReader(string(input))
	output, err := jq.Output()
	if err != nil {
		t.Fatal(err)
	}
	var data object
	if err := Decode(output, &data); err != nil {
		t.Fatal(err)
	}
	return Analyze(data, nil, "")
}

func validate(t *testing.T, data object) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inventory.json")
	if err := WriteJSON(path, data, false); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("sh", "validate.sh", path).CombinedOutput()
	return string(output), err
}

func firstInstallation(data object) object {
	return dict(list(dict(dict(list(data["packages"])[0])["installations"])["darwin"])[0])
}

func TestValidInventory(t *testing.T) {
	if output, err := validate(t, normalize(t, rawFixture())); err != nil {
		t.Fatal(output)
	}
}

func TestNormalizationPreservesScopeAndVersion(t *testing.T) {
	raw := rawFixture()
	profile := dict(raw[0])
	original := dict(list(profile["packages"])[0])
	system, renamed := DeepCopy(original), DeepCopy(original)
	system["scope"] = "system"
	renamed["version"], renamed["name"] = "2.0", "EXAMPLE"
	profile["packages"] = append(list(profile["packages"]), DeepCopy(original), system, renamed)
	data := normalize(t, raw)
	if len(list(data["packages"])) != 1 {
		t.Fatalf("packages = %d", len(list(data["packages"])))
	}
	got := set(list(dict(dict(list(data["packages"])[0])["installations"])["darwin"]), "scope", "version")
	want := []string{key("system", "1.0"), key("user", "1.0"), key("user", "2.0")}
	if !slices.Equal(got, want) {
		t.Fatalf("installations = %v", got)
	}
	if count, _ := integer(dict(list(data["profiles"])[0])["count"]); count != 1 {
		t.Fatalf("count = %d", count)
	}
	if output, err := validate(t, data); err != nil {
		t.Fatal(output)
	}
}

func TestInvalidDataIsRejected(t *testing.T) {
	measured := func(nar any) func(object) {
		return func(data object) {
			size := dict(firstInstallation(data)["size"])
			size["status"] = "available"
			if nar != nil {
				size["narBytes"], size["closureBytes"], size["source"] = nar, 10, "local-store"
			}
		}
	}
	set := func(field string, value any) func(object) {
		return func(data object) { firstInstallation(data)[field] = value }
	}
	cases := map[string]func(object){
		"schema version":  func(data object) { data["schemaVersion"] = 2 },
		"count mismatch":  func(data object) { dict(list(data["profiles"])[0])["count"] = 99 },
		"missing profile": func(data object) { data["profiles"] = list(data["profiles"])[:len(list(data["profiles"]))-1] },
		"duplicate ID": func(data object) {
			data["packages"] = append(list(data["packages"]), DeepCopy(list(data["packages"])[0]))
		},
		"unknown provider": set("provider", "unknown"),
		"path traversal":   set("declarations", []any{"../README.md"}),
		"absolute path":    set("declarations", []any{"/etc/passwd"}),
		"missing source":   set("declarations", []any{"missing-source.nix"}),
		"unknown profile": func(data object) {
			dict(dict(list(data["packages"])[0])["installations"])["other"] = []any{firstInstallation(data)}
		},
		"negative size":         measured(-1),
		"missing measured size": measured(nil),
		"invalid baseline": func(data object) {
			baseline := dict(dict(data["analysis"])["baseline"])
			baseline["available"], baseline["revision"] = true, "invalid"
		},
		"invalid selection":  func(data object) { dict(firstInstallation(data)["selection"])["kind"] = "guess" },
		"invalid store path": set("storePath", "/etc/passwd"),
	}
	valid := normalize(t, rawFixture())
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			data := DeepCopy(valid)
			mutate(data)
			if _, err := validate(t, data); err == nil {
				t.Fatal("validation should fail")
			}
		})
	}
}

func TestCurrentRepositoryProvenance(t *testing.T) {
	data, err := ReadJSON("../../data/inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	packages := object{}
	for _, pkg := range list(data["packages"]) {
		packages[str(dict(pkg)["id"])] = dict(pkg)["installations"]
	}
	at := func(id, profile string) object {
		return dict(list(dict(packages[id])[profile])[0])
	}
	if at("ghostty", "darwin")["manager"] != "Homebrew Cask" || at("ghostty", "linux-gui")["provider"] != "nixpkgs" {
		t.Fatal("ghostty provenance changed")
	}
	if _, ok := dict(packages["ghostty"])["linux-headless"]; ok {
		t.Fatal("ghostty should not be on linux-headless")
	}
	if at("codex", "darwin")["provider"] != "llm-agents" {
		t.Fatal("codex on darwin should come from llm-agents")
	}
	for _, profile := range []string{"linux-gui", "linux-headless", "nixos"} {
		if at("codex", profile)["provider"] != "official-binary" {
			t.Fatalf("codex on %s should be the official binary", profile)
		}
	}
	git := dict(at("git", "darwin")["selection"])
	var options []string
	for _, evidence := range list(git["evidence"]) {
		options = append(options, str(dict(evidence)["option"]))
	}
	if git["kind"] != "selected" || !slices.Contains(options, "programs.git.enable") {
		t.Fatalf("git selection = %v", git)
	}
	if dict(at("hm-session-vars.sh", "darwin")["selection"])["kind"] != "automatic" {
		t.Fatal("hm-session-vars.sh should be automatic")
	}
	// Git is enabled through programs.git rather than an explicit home.packages entry.
	var profiles []string
	for _, profile := range profileEntries {
		profiles = append(profiles, profile[0])
	}
	if got := sortedKeys(dict(packages["git"])); !slices.Equal(got, profiles) {
		t.Fatalf("git profiles = %v", got)
	}
}

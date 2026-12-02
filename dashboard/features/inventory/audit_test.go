package inventory

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func installation(changes object) object {
	item := object{"name": "example", "manager": "Nix", "provider": "nixpkgs", "version": "1", "scope": "user", "storePath": "/nix/store/a-example"}
	for name, value := range changes {
		item[name] = value
	}
	return item
}

func auditFixture(items object) object {
	if items == nil {
		items = object{"darwin": []any{installation(nil)}}
	}
	return object{"revision": strings.Repeat("a", 40), "packages": []any{object{"id": "example", "name": "example", "installations": items}}}
}

func analysis(data object) object { return dict(data["analysis"]) }

func TestNoBaselineIsNotAllAdded(t *testing.T) {
	result := analysis(Analyze(auditFixture(nil), nil, ""))
	if dict(result["baseline"])["available"] != false || len(list(result["changes"])) != 0 {
		t.Fatalf("analysis = %v", result)
	}
}

func TestAddRemoveAndHistoricalRecord(t *testing.T) {
	result := analysis(Analyze(auditFixture(object{"linux-gui": []any{installation(nil)}}), auditFixture(nil), ""))
	var got []string
	for _, change := range list(result["changes"]) {
		got = append(got, fmt.Sprintf("%v %v", dict(change)["profile"], dict(change)["kinds"]))
	}
	slices.Sort(got)
	if want := []string{"darwin [removed]", "linux-gui [added]"}; !slices.Equal(got, want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
	removed := dict(list(result["removedPackages"])[0])
	if fmt.Sprint(sortedKeys(dict(removed["installations"]))) != "[darwin]" {
		t.Fatalf("removed installations = %v", removed["installations"])
	}
	if fmt.Sprint(dict(removed["audit"])["changes"]) != "map[darwin:[removed]]" {
		t.Fatalf("removed audit = %v", removed["audit"])
	}
}

func TestVersionProviderAndScope(t *testing.T) {
	updated := auditFixture(object{"darwin": []any{installation(object{"version": "2", "provider": "llm-agents", "scope": "system"})}})
	change := dict(list(analysis(Analyze(updated, auditFixture(nil), ""))["changes"])[0])
	var kinds []string
	for _, kind := range list(change["kinds"]) {
		kinds = append(kinds, str(kind))
	}
	slices.Sort(kinds)
	if want := []string{"scope-changed", "source-changed", "version-changed"}; !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v", kinds)
	}
	if dict(list(change["before"])[0])["version"] != "1" || dict(list(change["after"])[0])["version"] != "2" {
		t.Fatal("before/after should hold the old and new installations")
	}
}

func TestMetadataAndRebuildDoNotCreateChanges(t *testing.T) {
	updated := auditFixture(object{"darwin": []any{installation(object{"size": object{"closureBytes": 999}, "storePath": "/nix/store/b-example"})}})
	if changes := list(analysis(Analyze(updated, auditFixture(nil), ""))["changes"]); len(changes) != 0 {
		t.Fatalf("changes = %v", changes)
	}
}

func TestSameBinaryInTwoScopesIsNotDuplicate(t *testing.T) {
	data := auditFixture(object{"darwin": []any{installation(nil), installation(object{"scope": "system"})}})
	if count := analysis(Analyze(data, nil, ""))["duplicateCount"]; count != 0 {
		t.Fatalf("duplicateCount = %v", count)
	}
}

func TestDifferentEnvironmentIsNotDuplicate(t *testing.T) {
	data := auditFixture(object{"darwin": []any{installation(nil)}, "linux-gui": []any{installation(object{"provider": "homebrew", "storePath": nil})}})
	if count := analysis(Analyze(data, nil, ""))["duplicateCount"]; count != 0 {
		t.Fatalf("duplicateCount = %v", count)
	}
}

func TestDifferentBinaryAndDifferentProviderAreCandidates(t *testing.T) {
	for _, candidate := range []object{
		installation(object{"storePath": "/nix/store/b-example"}),
		installation(object{"manager": "Homebrew Cask", "provider": "homebrew", "storePath": nil}),
	} {
		t.Run(fmt.Sprint(candidate["manager"]), func(t *testing.T) {
			data := Analyze(auditFixture(object{"darwin": []any{installation(nil), candidate}}), nil, "")
			if count := analysis(data)["duplicateCount"]; count != 1 {
				t.Fatalf("duplicateCount = %v", count)
			}
			audit := dict(dict(list(data["packages"])[0])["audit"])
			if dict(audit["duplicates"])["darwin"] != true {
				t.Fatalf("audit = %v", audit)
			}
		})
	}
}

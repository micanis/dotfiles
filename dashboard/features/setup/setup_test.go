// Package setup keeps displayed bootstrap commands aligned with the repository's entrypoint.
package setup

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAllProfilesUseExistingEntrypoints(t *testing.T) {
	var data map[string]struct {
		Command *string `json:"command"`
		Note    string  `json:"note"`
	}
	content, err := os.ReadFile("data/setup.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &data); err != nil {
		t.Fatal(err)
	}
	if len(data) != 4 {
		t.Fatalf("profiles = %v", data)
	}
	prefix := "curl -fsSL https://raw.githubusercontent.com/micanis/dotfiles/main/bootstrap/install.sh | "
	if command := data["darwin"].Command; command == nil || *command != prefix+"sh" {
		t.Fatalf("darwin command = %v", command)
	}
	installer, err := os.ReadFile("../../../bootstrap/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"linux-gui", "linux-headless"} {
		if !strings.Contains(string(installer), profile) {
			t.Fatalf("installer does not know %s", profile)
		}
		if command := data[profile].Command; command == nil || *command != prefix+"sh -s -- "+profile {
			t.Fatalf("%s command = %v", profile, command)
		}
	}
	if data["nixos"].Command != nil || !strings.Contains(data["nixos"].Note, "ハードウェア設定") {
		t.Fatalf("nixos = %+v", data["nixos"])
	}
}

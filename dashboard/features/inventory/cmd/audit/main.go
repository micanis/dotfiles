// Command audit adds history changes and duplicate candidates to an inventory file in place.
package main

import (
	"flag"
	"log"

	"github.com/micanis/dotfiles/dashboard/features/inventory"
)

func main() {
	repo := flag.String("repo", "..", "dotfiles repository")
	feature := flag.String("feature", "features/inventory", "directory holding export.nix")
	tools := flag.String("tools", ".tools", "cache directory for evaluated baselines")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: audit [-repo dir] [-feature dir] [-tools dir] inventory.json")
	}
	path := flag.Arg(0)
	data, err := inventory.ReadJSON(path)
	if err != nil {
		log.Fatal(err)
	}
	previous, reason := inventory.Baseline(*repo, *feature, *tools, data)
	if err := inventory.WriteJSON(path, inventory.Analyze(data, previous, reason), false); err != nil {
		log.Fatal(err)
	}
}

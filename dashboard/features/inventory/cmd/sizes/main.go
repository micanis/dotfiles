// Command sizes adds Nix size metadata to an inventory file in place.
package main

import (
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/micanis/dotfiles/dashboard/features/inventory"
)

func main() {
	refresh := flag.Bool("refresh", false, "ignore cached measurements")
	cachePath := flag.String("cache", ".tools/package-sizes.json", "measurement cache")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: sizes [-refresh] [-cache path] inventory.json")
	}
	path := flag.Arg(0)
	cached := map[string]any{}
	if cache, err := inventory.ReadJSON(*cachePath); err == nil {
		if entries, ok := cache["entries"].(map[string]any); ok {
			cached = entries
		}
	}
	data, err := inventory.ReadJSON(path)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Checking Nix size metadata (no package builds or downloads)...")
	result, measurements := inventory.CollectSizes(data, cached, inventory.QueryNix, time.Now(), *refresh)
	if err := inventory.WriteJSON(*cachePath, map[string]any{"version": 1, "entries": measurements}, true); err != nil {
		log.Fatal(err)
	}
	if err := inventory.WriteJSON(path, result, true); err != nil {
		log.Fatal(err)
	}
	known, total := inventory.KnownSizes(result)
	fmt.Printf("Size metadata: %d/%d Nix installations available; others remain unknown.\n", known, total)
}

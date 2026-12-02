// runcat-metrics writes Claude Code and Codex usage in RunCat Neo's custom metrics format.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 2 {
		usage()
	}
	switch os.Args[1] {
	case "install":
		os.Exit(runInstall(os.Stdout, os.Stderr))
	case "claude-status":
		os.Exit(runClaudeStatus(os.Stdin, os.Stdout, os.Stderr))
	case "codex-hook":
		os.Exit(runCodexHook(os.Stdin, os.Stdout, os.Stderr))
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: runcat-metrics install|claude-status|codex-hook")
	os.Exit(2)
}

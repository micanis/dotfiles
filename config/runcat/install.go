package main

// Install RunCat hooks without replacing existing Claude or Codex settings.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Commands written by earlier generations of this installer, rewritten to the current binary.
const (
	storeBinary  = `/nix/store/[^/]+/bin/runcat-metrics`
	storeScripts = `/nix/store/[^/]+-runcat/`
	codexEnv     = `CODEX_HOME=\S+ RUNCAT_CODEX_TITLE=(?:'[^']*'|\S+) `
)

var (
	oldClaudeCommand = regexp.MustCompile(`^(?:/usr/bin/python3 ` + storeScripts + `claude-status\.py|` + storeBinary + ` claude-status)$`)
	oldCodexCommand  = regexp.MustCompile(`^` + codexEnv + `(?:/usr/bin/python3 ` + storeScripts + `codex-hook\.py|` + storeBinary + ` codex-hook)$`)
	unsafeShellChar  = regexp.MustCompile(`[^\w@%+=:,./-]`)
)

func runInstall(stdout, stderr io.Writer) int {
	home, err := os.UserHomeDir()
	if err == nil {
		var binary string
		if binary, err = os.Executable(); err == nil {
			if binary, err = filepath.EvalSymlinks(binary); err == nil {
				err = install(home, binary, stdout)
			}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "RunCat install: %v\n", err)
		return 1
	}
	return 0
}

// shellQuote mirrors Python's shlex.quote.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !unsafeShellChar.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func readSettings(path string) (*object, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return &object{}, nil
	}
	v, err := readJSONFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	o, ok := v.(*object)
	if !ok {
		return nil, fmt.Errorf("%s: top level is not an object", path)
	}
	return o, nil
}

func writeSettings(path string, data *object) error {
	return writeFileAtomic(path, append(encodeJSON(data, 2), '\n'))
}

func placeholder(dir, title, symbol string) error {
	output := filepath.Join(dir, "runcat-usage.json")
	if _, err := os.Stat(output); err == nil {
		return nil
	}
	return writeSettings(output, newObject(
		"title", title,
		"symbol", symbol,
		"metrics", []any{newObject("title", "Status", "formattedValue", "Waiting for a session")},
		"lastUpdatedDate", utcNow(),
	))
}

// isCommand reports whether v == {"type": "command", "command": command}.
func isCommand(v any, command string) bool {
	o, ok := v.(*object)
	if !ok || len(o.members) != 2 {
		return false
	}
	t, _ := o.get("type")
	c, _ := o.get("command")
	return t == "command" && c == command
}

func installClaude(home, binary string, stdout io.Writer) error {
	claudeHome := filepath.Join(home, ".claude")
	settingsPath := filepath.Join(claudeHome, "settings.json")
	settings, err := readSettings(settingsPath)
	if err != nil {
		return err
	}
	command := shellQuote(binary) + " claude-status"
	previous := "/usr/bin/python3 " + shellQuote(filepath.Join(home, ".local/share/dotfiles/config/runcat/claude-status.py"))
	existing, _ := settings.get("statusLine")
	ours := false
	if o, ok := existing.(*object); ok {
		if t, _ := o.get("type"); t == "command" {
			raw, found := o.get("command")
			c, isString := raw.(string)
			if found && !isString {
				return errors.New("Claude statusLine command is not a string")
			}
			ours = oldClaudeCommand.MatchString(c)
		}
	}
	if truthy(existing) && !isCommand(existing, command) && !isCommand(existing, previous) && !ours {
		fmt.Fprintln(stdout, "Claude statusLine already exists; left unchanged.")
		return nil
	}
	settings.set("statusLine", newObject("type", "command", "command", command))
	if err := writeSettings(settingsPath, settings); err != nil {
		return err
	}
	return placeholder(claudeHome, "Claude Code (NPO)", "staroflife")
}

func installCodex(codexHome, binary, previousScript, title string) error {
	path := filepath.Join(codexHome, "hooks.json")
	data, err := readSettings(path)
	if err != nil {
		return err
	}
	hooks, ok := data.setDefault("hooks", &object{}).(*object)
	if !ok {
		return fmt.Errorf("%s: hooks is not an object", path)
	}
	stop, ok := hooks.setDefault("Stop", []any{}).([]any)
	if !ok {
		return fmt.Errorf("%s: hooks.Stop is not a list", path)
	}
	env := "CODEX_HOME=" + shellQuote(codexHome) + " RUNCAT_CODEX_TITLE=" + shellQuote(title) + " "
	command := env + shellQuote(binary) + " codex-hook"
	previous := env + "/usr/bin/python3 " + shellQuote(previousScript)
	present := false
	for _, g := range stop {
		group, ok := g.(*object)
		if !ok {
			return fmt.Errorf("%s: Stop entry is not an object", path)
		}
		entries, ok := group.get("hooks")
		if !ok {
			continue
		}
		list, ok := entries.([]any)
		if !ok {
			return fmt.Errorf("%s: Stop hooks is not a list", path)
		}
		for _, h := range list {
			hook, ok := h.(*object)
			if !ok {
				return fmt.Errorf("%s: hook is not an object", path)
			}
			raw, found := hook.get("command")
			old, isString := raw.(string)
			if found && !isString {
				return fmt.Errorf("%s: hook command is not a string", path)
			}
			if old == previous || oldCodexCommand.MatchString(old) {
				hook.set("command", command)
				old = command
			}
			if old == command {
				present = true
			}
		}
	}
	if !present {
		hooks.set("Stop", append(stop, newObject("hooks", []any{newObject("type", "command", "command", command, "timeout", 5)})))
	}
	if err := writeSettings(path, data); err != nil {
		return err
	}
	return placeholder(codexHome, title, "camera.aperture")
}

func install(home, binary string, stdout io.Writer) error {
	if err := installClaude(home, binary, stdout); err != nil {
		return err
	}
	previous := filepath.Join(home, ".local/share/dotfiles/config/runcat/codex-hook.py")
	if err := installCodex(filepath.Join(home, ".codex"), binary, previous, "Codex (current login)"); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "RunCat sources installed.")
	return nil
}

package main

// Claude Code status line: writes the snapshot and prints the model name as the status text.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func runClaudeStatus(stdin io.Reader, stdout, stderr io.Writer) int {
	model, err := claudeStatus(stdin, claudeOutFile())
	if err != nil {
		fmt.Fprintf(stderr, "RunCat Claude status: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, model)
	return 0
}

func claudeOutFile() string {
	if path, ok := os.LookupEnv("RUNCAT_OUT_FILE"); ok {
		return path
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "runcat-usage.json")
}

func claudeStatus(stdin io.Reader, output string) (string, error) {
	input, err := decodeJSON(stdin)
	if err != nil {
		return "", err
	}
	data, ok := input.(*object)
	if !ok {
		return "", errors.New("status input is not an object")
	}
	modelInfo, err := field(data, "model")
	if err != nil {
		return "", err
	}
	model := "Claude Code"
	if name, ok := modelInfo.get("display_name"); ok && truthy(name) {
		s, ok := name.(string)
		if !ok {
			return "", errors.New("display_name is not a string")
		}
		model = s
	}
	metrics := []any{newObject("title", "Model", "formattedValue", model)}
	limits, err := field(data, "rate_limits")
	if err != nil {
		return "", err
	}
	for _, w := range [][2]string{{"5h", "five_hour"}, {"7d", "seven_day"}} {
		window, err := field(limits, w[1])
		if err != nil {
			return "", err
		}
		raw, _ := window.get("used_percentage")
		used, ok := number(raw, false)
		if !ok {
			continue
		}
		// max(0, min(100, used))
		value := used
		if !(value < 100) {
			value = 100
		}
		if !(value > 0) {
			value = 0
		}
		metrics = append(metrics, newObject("title", w[0], "formattedValue", pyG(value)+"%", "normalizedValue", value/100))
	}
	snapshot := newObject(
		"title", "Claude Code (NPO)",
		"symbol", "staroflife",
		"metrics", metrics,
		"lastUpdatedDate", utcNow(),
	)
	if len(metrics) > 1 {
		bar, _ := metrics[1].(*object).get("formattedValue")
		snapshot.set("metricsBarValue", bar)
	}
	if err := writeFileAtomic(output, encodeJSON(snapshot, 0)); err != nil {
		return "", err
	}
	return model, nil
}

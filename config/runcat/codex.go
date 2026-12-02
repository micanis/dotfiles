package main

// Codex Stop hook, based on RunCat Neo's official Codex sample. It never fails the
// turn: errors go to stderr and the hook always answers "{}".

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

type codexConfig struct {
	out   string
	title string
}

func codexConfigFromEnv() codexConfig {
	codexHome, ok := os.LookupEnv("CODEX_HOME")
	if !ok {
		home, _ := os.UserHomeDir()
		codexHome = filepath.Join(home, ".codex")
	}
	out, ok := os.LookupEnv("RUNCAT_OUT_FILE")
	if !ok {
		out = filepath.Join(codexHome, "runcat-usage.json")
	}
	title, ok := os.LookupEnv("RUNCAT_CODEX_TITLE")
	if !ok {
		title = "Codex (current login)"
	}
	return codexConfig{out, title}
}

func runCodexHook(stdin io.Reader, stdout, stderr io.Writer) int {
	if err := codexHook(stdin, codexConfigFromEnv()); err != nil {
		fmt.Fprintf(stderr, "RunCat Codex hook: %v\n", err)
	}
	fmt.Fprintln(stdout, "{}")
	return 0
}

func codexHook(stdin io.Reader, cfg codexConfig) error {
	input, err := decodeJSON(stdin)
	if err != nil {
		return err
	}
	hookInput, ok := input.(*object)
	if !ok {
		hookInput = &object{}
	}
	return writeCodexSnapshot(hookInput, cfg)
}

func percentageMetric(title string, raw any) *object {
	used, ok := number(raw, true)
	if !ok {
		return nil
	}
	// max(0.0, min(float(used), 100.0))
	clamped := used
	if 100 < clamped {
		clamped = 100
	}
	if !(clamped > 0) {
		clamped = 0
	}
	// round(x, 4) rounds the exact binary value, as FormatFloat does.
	normalized, _ := strconv.ParseFloat(strconv.FormatFloat(clamped/100, 'f', 4, 64), 64)
	formatted := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(clamped, 'f', 1, 64), "0"), ".")
	return newObject("title", title, "formattedValue", formatted+"%", "normalizedValue", normalized)
}

func windowTitle(raw any) string {
	minutes, ok := number(raw, true)
	if !ok {
		return ""
	}
	switch {
	case math.Mod(minutes, 1440) == 0:
		return pyG(minutes/1440) + "d"
	case math.Mod(minutes, 60) == 0:
		return pyG(minutes/60) + "h"
	}
	return pyG(minutes) + "m"
}

// latestTokenCount returns the last token_count payload in the transcript, or nil.
func latestTokenCount(transcriptPath any) (*object, error) {
	if !truthy(transcriptPath) {
		return nil, nil
	}
	path, ok := transcriptPath.(string)
	if !ok {
		return nil, errors.New("transcript_path is not a string")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	if !utf8.Valid(data) {
		return nil, errors.New("transcript is not valid UTF-8")
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	var latest *object
	for _, line := range strings.Split(text, "\n") {
		parsed, err := decodeJSON(strings.NewReader(line))
		if err != nil {
			continue
		}
		event, ok := parsed.(*object)
		if !ok {
			return nil, errors.New("transcript event is not an object")
		}
		payload, err := field(event, "payload")
		if err != nil {
			return nil, err
		}
		if t, _ := payload.get("type"); t == "token_count" {
			latest = payload
		}
	}
	return latest, nil
}

func contextMetric(tokenCount *object) (*object, error) {
	if tokenCount == nil {
		tokenCount = &object{}
	}
	info, err := field(tokenCount, "info")
	if err != nil {
		return nil, err
	}
	usage, err := field(info, "last_token_usage")
	if err != nil {
		return nil, err
	}
	rawUsed, _ := usage.get("total_tokens")
	rawWindow, _ := info.get("model_context_window")
	used, ok1 := number(rawUsed, true)
	window, ok2 := number(rawWindow, true)
	if !ok1 || !ok2 || window <= 0 {
		return nil, nil
	}
	return percentageMetric("Context", used/window*100), nil
}

func rateLimitMetrics(tokenCount *object) ([]any, error) {
	if tokenCount == nil {
		tokenCount = &object{}
	}
	limits, err := field(tokenCount, "rate_limits")
	if err != nil {
		return nil, err
	}
	var metrics []any
	seen := map[string]bool{}
	for _, key := range []string{"primary", "secondary"} {
		limit, err := field(limits, key)
		if err != nil {
			return nil, err
		}
		rawWindow, _ := limit.get("window_minutes")
		title := windowTitle(rawWindow)
		if title == "" || seen[title] {
			continue
		}
		rawUsed, _ := limit.get("used_percent")
		if metric := percentageMetric(title, rawUsed); metric != nil {
			metrics = append(metrics, metric)
			seen[title] = true
		}
	}
	return metrics, nil
}

func writeCodexSnapshot(hookInput *object, cfg codexConfig) error {
	model := ""
	if raw, _ := hookInput.get("model"); raw != nil {
		if s, ok := raw.(string); ok {
			model = strings.TrimSpace(s)
		}
	}
	if model == "" {
		model = "Codex"
	}
	transcript, _ := hookInput.get("transcript_path")
	tokenCount, err := latestTokenCount(transcript)
	if err != nil {
		return err
	}
	rateMetrics, err := rateLimitMetrics(tokenCount)
	if err != nil {
		return err
	}
	// Keep the last good snapshot when this turn has no rate limit data.
	if _, err := os.Stat(cfg.out); err == nil && (tokenCount == nil || len(rateMetrics) == 0) {
		return nil
	}
	context, err := contextMetric(tokenCount)
	if err != nil {
		return err
	}
	metrics := []any{newObject("title", "Model", "formattedValue", model)}
	if context != nil {
		metrics = append(metrics, context)
	}
	metrics = append(metrics, rateMetrics...)
	snapshot := newObject(
		"title", cfg.title,
		"symbol", "camera.aperture",
		"metrics", metrics,
		"lastUpdatedDate", utcNow(),
	)
	if len(rateMetrics) > 0 {
		bar, _ := rateMetrics[0].(*object).get("formattedValue")
		snapshot.set("metricsBarValue", bar)
	}
	return writeFileAtomic(cfg.out, encodeJSON(snapshot, 0))
}

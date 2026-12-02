package inventory

// Collect NAR sizes from metadata only; never realise or download a package.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	CacheURL     = "https://cache.nixos.org"
	cacheChunk   = 20
	cacheWorkers = 4
	negativeTTL  = time.Hour
)

var (
	storePath = regexp.MustCompile(`^/nix/store/[0-9abcdfghijklmnpqrsvwxyz]{32}-[^/\x00-\x1f]+$`)
	checkedAt = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`)
)

// Query returns path-info objects by store path; store "" is the local store.
type Query func(paths []string, store string) map[string]object

func Timestamp(now time.Time) string {
	return now.UTC().Format("2006-01-02T15:04:05Z")
}

func Unavailable(status string, now *time.Time) object {
	var checked any
	if now != nil {
		checked = Timestamp(*now)
	}
	return object{"status": status, "narBytes": nil, "closureBytes": nil, "source": nil, "checkedAt": checked}
}

func validMeasurement(value object) bool {
	nar, okNar := integer(value["narBytes"])
	closure, okClosure := integer(value["closureBytes"])
	source := str(value["source"])
	return value["status"] == "available" && okNar && okClosure && 0 <= nar && nar <= closure &&
		(source == "local-store" || source == "binary-cache") && checkedAt.MatchString(str(value["checkedAt"]))
}

func QueryNix(paths []string, store string) map[string]object {
	if len(paths) == 0 {
		return map[string]object{}
	}
	if store == "" {
		return queryBatch(paths, store)
	}
	// A cold narinfo cache (always the case in CI) makes one query over every
	// closure slower than the timeout. Small chunks keep each query short, and
	// a failed chunk loses only its own paths.
	chunks := slices.Collect(slices.Chunk(paths, cacheChunk))
	results := make([]map[string]object, len(chunks))
	work := make(chan int)
	var wait sync.WaitGroup
	for range cacheWorkers {
		wait.Go(func() {
			for index := range work {
				results[index] = queryBatch(chunks[index], store)
			}
		})
	}
	for index := range chunks {
		work <- index
	}
	close(work)
	wait.Wait()
	merged := map[string]object{}
	for _, result := range results {
		for path, info := range result {
			merged[path] = info
		}
	}
	return merged
}

func queryBatch(paths []string, store string) map[string]object {
	command := []string{"nix", "path-info", "--json", "--json-format", "1", "--closure-size", "--stdin"}
	timeout := 15 * time.Second
	if store != "" {
		command = append(command, "--store", store, "--option", "download-attempts", "1",
			"--option", "connect-timeout", "3", "--option", "stalled-download-timeout", "5")
		timeout = 45 * time.Second
	} else {
		command = append(command, "--offline")
	}
	stdout, stderr, err := runPaths(command, paths, timeout)
	// Older Nix versions do not have --json-format. Keep the metadata reader
	// compatible without falling back to a command that realises paths.
	if err != nil && strings.Contains(stderr, "--json-format") && strings.Contains(stderr, "unrecogn") {
		position := slices.Index(command, "--json-format")
		command = slices.Delete(command, position, position+2)
		stdout, stderr, err = runPaths(command, paths, timeout)
	}
	result, parseErr := parsePathInfo(stdout)
	if parseErr != nil {
		if err == nil {
			err = parseErr
		}
		// Size is optional metadata. A failed cache must not prevent publishing
		// the package list, and missing metadata must never become zero bytes.
		fmt.Fprintf(os.Stderr, "warning: size query for %d paths failed (%v%s); they remain unknown.\n", len(paths), err, lastLine(stderr))
		return map[string]object{}
	}
	return result
}

var invalidPath = regexp.MustCompile(`path '(/nix/store/[^']+)' is not valid`)

// runPaths queries paths, dropping each one Nix reports as missing. Newer Nix
// fails the whole query on the first missing path instead of returning null.
func runPaths(command, paths []string, timeout time.Duration) (string, string, error) {
	paths = slices.Clone(paths)
	for {
		stdout, stderr, err := run(command, strings.Join(paths, "\n")+"\n", timeout)
		match := invalidPath.FindStringSubmatch(stderr)
		if err == nil || match == nil || len(paths) == 1 || !slices.Contains(paths, match[1]) {
			return stdout, stderr, err
		}
		paths = slices.DeleteFunc(paths, func(path string) bool { return path == match[1] })
	}
}

func lastLine(stderr string) string {
	if stderr = strings.TrimSpace(stderr); stderr == "" {
		return ""
	}
	return ": " + stderr[strings.LastIndex(stderr, "\n")+1:]
}

// run is replaced in tests so no real nix command is started.
var run = func(command []string, input string, timeout time.Duration) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	process := exec.CommandContext(ctx, command[0], command[1:]...)
	process.Stdin = strings.NewReader(input)
	var stdout, stderr strings.Builder
	process.Stdout, process.Stderr = &stdout, &stderr
	err := process.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return stdout.String(), stderr.String(), err
}

func parsePathInfo(output string) (map[string]object, error) {
	var data any
	if err := Decode([]byte(output), &data); err != nil {
		return nil, err
	}
	result := map[string]object{}
	switch value := data.(type) {
	case []any:
		for _, item := range value {
			if info := dict(item); info != nil && str(info["path"]) != "" {
				result[str(info["path"])] = info
			}
		}
	case object:
		for path, item := range value {
			if info := dict(item); info != nil {
				result[path] = info
			}
		}
	}
	return result, nil
}

// CollectSizes returns a copy of the inventory with sizes, and the updated cache.
func CollectSizes(inventory, cached object, query Query, now time.Time, refresh bool) (object, object) {
	result := DeepCopy(inventory)
	items := installations(result)
	var paths []string
	for _, item := range items {
		if path := str(item["storePath"]); item["manager"] == "Nix" && storePath.MatchString(path) && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)

	measurements := map[string]object{}
	for _, path := range paths {
		value := dict(cached[path])
		if refresh || value == nil {
			continue
		}
		if validMeasurement(value) {
			measurements[path] = value
		} else if value["status"] == "unavailable" {
			checked, err := time.Parse(time.RFC3339, str(value["checkedAt"]))
			if age := now.Sub(checked); err == nil && age >= 0 && age < negativeTTL {
				measurements[path] = Unavailable("unavailable", &checked)
			}
		}
	}

	for _, store := range []string{"", CacheURL} {
		var pending []string
		for _, path := range paths {
			measured, ok := measurements[path]
			if !ok || (store == "" && measured["status"] == "unavailable") {
				pending = append(pending, path)
			}
		}
		if len(pending) == 0 {
			break
		}
		information := query(pending, store)
		source := "local-store"
		if store != "" {
			source = "binary-cache"
		}
		for _, path := range pending {
			info, ok := information[path]
			if !ok {
				continue
			}
			candidate := object{"status": "available", "narBytes": info["narSize"], "closureBytes": info["closureSize"],
				"source": source, "checkedAt": Timestamp(now)}
			if validMeasurement(candidate) {
				measurements[path] = candidate
			}
		}
	}

	for _, path := range paths {
		if _, ok := measurements[path]; !ok {
			measurements[path] = Unavailable("unavailable", &now)
		}
	}
	for _, item := range items {
		if item["manager"] != "Nix" {
			item["size"] = Unavailable("unsupported", nil)
		} else if measured, ok := measurements[str(item["storePath"])]; ok {
			item["size"] = measured
		} else {
			item["size"] = Unavailable("unavailable", &now)
		}
	}
	updated := object{}
	for path, value := range cached {
		updated[path] = value
	}
	for path, value := range measurements {
		updated[path] = value
	}
	return result, updated
}

// KnownSizes counts Nix installations with a measured size.
func KnownSizes(inventory object) (known, total int) {
	for _, item := range installations(inventory) {
		if item["manager"] == "Nix" {
			total++
			if dict(item["size"])["status"] == "available" {
				known++
			}
		}
	}
	return known, total
}

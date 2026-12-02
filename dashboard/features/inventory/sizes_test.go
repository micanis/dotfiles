package inventory

// Size collection must stay read-only and distinguish missing values from zero.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	pathA = "/nix/store/" + strings.Repeat("a", 32) + "-example-a"
	pathB = "/nix/store/" + strings.Repeat("b", 32) + "-example-b"
	now   = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
)

func sizeFixture(paths ...string) object {
	if len(paths) == 0 {
		paths = []string{pathA, pathB}
	}
	gui := []any{}
	for _, path := range paths {
		gui = append(gui, object{"manager": "Nix", "storePath": path})
	}
	return object{"packages": []any{object{"installations": object{
		"darwin":    []any{object{"manager": "Nix", "storePath": paths[0]}},
		"linux-gui": gui,
		"other":     []any{object{"manager": "Homebrew Cask", "storePath": nil}},
	}}}}
}

func size(data object, profile string, index int) object {
	return dict(dict(list(dict(dict(list(data["packages"])[0])["installations"])[profile])[index])["size"])
}

type call struct {
	paths []string
	store string
}

// recorder answers queries in order, repeating the last answer.
type recorder struct {
	answers []map[string]object
	calls   []call
}

func (r *recorder) query(paths []string, store string) map[string]object {
	r.calls = append(r.calls, call{slices.Clone(paths), store})
	if len(r.answers) == 0 {
		return map[string]object{}
	}
	answer := r.answers[0]
	if len(r.answers) > 1 {
		r.answers = r.answers[1:]
	}
	return answer
}

func info(nar, closure any) object { return object{"narSize": nar, "closureSize": closure} }

func number(value int) json.Number { return json.Number(fmt.Sprint(value)) }

func TestLocalAndCacheMetadataAreDeduplicated(t *testing.T) {
	r := &recorder{answers: []map[string]object{{pathA: info(number(12), number(32))}, {pathB: info(number(14), number(64))}}}
	result, cached := CollectSizes(sizeFixture(), object{}, r.query, now, false)
	want := []call{{[]string{pathA, pathB}, ""}, {[]string{pathB}, CacheURL}}
	if fmt.Sprint(r.calls) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	if size(result, "darwin", 0)["source"] != "local-store" || size(result, "linux-gui", 1)["source"] != "binary-cache" {
		t.Fatal("sources not recorded per store")
	}
	if bytes, _ := integer(dict(cached[pathB])["closureBytes"]); bytes != 64 {
		t.Fatalf("cached closure = %v", bytes)
	}
	other := size(result, "other", 0)
	if other["status"] != "unsupported" || other["closureBytes"] != nil {
		t.Fatalf("non-Nix size = %v", other)
	}
}

func TestMissingAndZeroAreDifferent(t *testing.T) {
	r := &recorder{answers: []map[string]object{{pathA: info(number(0), number(0))}, {}}}
	result, _ := CollectSizes(sizeFixture(), object{}, r.query, now, false)
	if bytes, ok := integer(size(result, "darwin", 0)["closureBytes"]); !ok || bytes != 0 || size(result, "darwin", 0)["status"] != "available" {
		t.Fatal("zero size must stay a measured zero")
	}
	missing := size(result, "linux-gui", 1)
	if missing["status"] != "unavailable" || missing["closureBytes"] != nil {
		t.Fatalf("missing size = %v", missing)
	}
}

func TestPositiveCacheNeedsNoQuery(t *testing.T) {
	cached := object{pathA: object{"status": "available", "narBytes": number(12), "closureBytes": number(32),
		"source": "binary-cache", "checkedAt": Timestamp(now.Add(-30 * 24 * time.Hour))}}
	r := &recorder{}
	result, _ := CollectSizes(sizeFixture(pathA), cached, r.query, now, false)
	if len(r.calls) != 0 {
		t.Fatalf("unexpected queries %v", r.calls)
	}
	if bytes, _ := integer(size(result, "darwin", 0)["closureBytes"]); bytes != 32 {
		t.Fatalf("closure = %v", bytes)
	}
}

func TestNegativeCacheStillChecksNewLocalInstallation(t *testing.T) {
	checked := now.Add(-10 * time.Minute)
	r := &recorder{answers: []map[string]object{{pathA: info(number(10), number(20))}}}
	result, _ := CollectSizes(sizeFixture(pathA), object{pathA: Unavailable("unavailable", &checked)}, r.query, now, false)
	if fmt.Sprint(r.calls) != fmt.Sprint([]call{{[]string{pathA}, ""}}) {
		t.Fatalf("calls = %v", r.calls)
	}
	if size(result, "darwin", 0)["status"] != "available" {
		t.Fatal("local measurement should replace the negative cache")
	}
}

func TestNegativeCacheSkipsRemoteUntilExpiry(t *testing.T) {
	checked := now.Add(-10 * time.Minute)
	cached := object{pathA: Unavailable("unavailable", &checked)}
	r := &recorder{}
	result, _ := CollectSizes(sizeFixture(pathA), cached, r.query, now, false)
	if fmt.Sprint(r.calls) != fmt.Sprint([]call{{[]string{pathA}, ""}}) {
		t.Fatalf("calls = %v", r.calls)
	}
	if size(result, "darwin", 0)["checkedAt"] != dict(cached[pathA])["checkedAt"] {
		t.Fatal("negative cache time should be kept")
	}
	expired := now.Add(-2 * time.Hour)
	r = &recorder{}
	CollectSizes(sizeFixture(pathA), object{pathA: Unavailable("unavailable", &expired)}, r.query, now, false)
	if len(r.calls) != 2 {
		t.Fatalf("expired negative cache should query both stores, got %v", r.calls)
	}
}

func TestBadMetadataIsNotPublishedAsSize(t *testing.T) {
	r := &recorder{answers: []map[string]object{{pathA: info(number(20), number(10)), pathB: info(true, number(10))}}}
	result, _ := CollectSizes(sizeFixture(), object{}, r.query, now, false)
	if size(result, "darwin", 0)["closureBytes"] != nil || size(result, "linux-gui", 1)["closureBytes"] != nil {
		t.Fatal("invalid metadata must not become a size")
	}
}

func TestRefreshBypassesNegativeCache(t *testing.T) {
	r := &recorder{}
	CollectSizes(sizeFixture(pathA), object{pathA: Unavailable("unavailable", &now)}, r.query, now, true)
	if len(r.calls) != 2 {
		t.Fatalf("calls = %v", r.calls)
	}
}

func stubRun(t *testing.T, fake func(command []string, input string, timeout time.Duration) (string, string, error)) {
	original := run
	run = fake
	t.Cleanup(func() { run = original })
}

func TestQueriesOnlyPathInfoAndTimesOutSafely(t *testing.T) {
	var command []string
	var stdin string
	var limit time.Duration
	stubRun(t, func(c []string, input string, timeout time.Duration) (string, string, error) {
		command, stdin, limit = c, input, timeout
		return "", "", context.DeadlineExceeded
	})
	if result := QueryNix([]string{pathA}, CacheURL); len(result) != 0 {
		t.Fatalf("timeout should yield no sizes, got %v", result)
	}
	if !slices.Equal(command[:2], []string{"nix", "path-info"}) || !slices.Contains(command, "--closure-size") {
		t.Fatalf("command = %v", command)
	}
	if stdin != pathA+"\n" || limit > 45*time.Second {
		t.Fatalf("stdin %q, timeout %v", stdin, limit)
	}
}

func TestCacheQueriesAreChunkedAndKeepPartialResults(t *testing.T) {
	var paths []string
	for i := range cacheChunk + 1 {
		paths = append(paths, fmt.Sprintf("/nix/store/%s%d-p%d", strings.Repeat("a", 31), i%10, i))
	}
	calls := make(chan int, 2)
	stubRun(t, func(_ []string, input string, _ time.Duration) (string, string, error) {
		chunk := strings.Fields(input)
		calls <- len(chunk)
		if len(chunk) == 1 {
			return "", "", context.DeadlineExceeded
		}
		answer := object{}
		for _, path := range chunk {
			answer[path] = info(1, 2)
		}
		data, _ := Encode(answer, false)
		return string(data), "", nil
	})
	result := QueryNix(paths, CacheURL)
	if len(calls) != 2 || len(result) != cacheChunk {
		t.Fatalf("%d queries, %d results", len(calls), len(result))
	}
	for _, path := range paths[:cacheChunk] {
		if _, ok := result[path]; !ok {
			t.Fatalf("missing %s", path)
		}
	}
}

func TestOlderNixJSONFormatFallback(t *testing.T) {
	var commands [][]string
	stubRun(t, func(c []string, _ string, _ time.Duration) (string, string, error) {
		commands = append(commands, slices.Clone(c))
		if len(commands) == 1 {
			return "", "unrecognised flag '--json-format'", fmt.Errorf("exit status 1")
		}
		return fmt.Sprintf(`[{"path": %q, "narSize": 10, "closureSize": 20}]`, pathA), "", nil
	})
	result := QueryNix([]string{pathA}, "")
	if closure, _ := integer(result[pathA]["closureSize"]); closure != 20 {
		t.Fatalf("result = %v", result)
	}
	last := commands[len(commands)-1]
	if slices.Contains(last, "--json-format") || !slices.Contains(last, "--offline") {
		t.Fatalf("fallback command = %v", last)
	}
}

func TestMissingPathIsDroppedAndOthersStillMeasured(t *testing.T) {
	var inputs []string
	stubRun(t, func(_ []string, input string, _ time.Duration) (string, string, error) {
		inputs = append(inputs, input)
		if strings.Contains(input, pathA) {
			return "", "error: path '" + pathA + "' is not valid", fmt.Errorf("exit status 1")
		}
		return fmt.Sprintf(`{%q: {"narSize": 10, "closureSize": 20}}`, pathB), "", nil
	})
	result := QueryNix([]string{pathA, pathB}, CacheURL)
	if _, ok := result[pathB]; !ok || len(result) != 1 || len(inputs) != 2 {
		t.Fatalf("result %v after inputs %q", result, inputs)
	}
}

//go:build browser

// Package browser runs against the production build, including its GitHub
// Pages subpath.
package browser

import (
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/micanis/dotfiles/dashboard/features/inventory"
	"github.com/mxschmitt/playwright-go"
)

type object = map[string]any

var (
	dashboard = func() string {
		_, file, _, _ := runtime.Caller(0)
		return filepath.Dir(filepath.Dir(filepath.Dir(file)))
	}()
	public  = filepath.Join(dashboard, "public")
	results = filepath.Join(dashboard, "test-results")

	origin  string
	baseURL string
	browser playwright.Browser
	expect  = playwright.NewPlaywrightAssertions()
)

var stylesheet = regexp.MustCompile(`<link\b[^>]*\brel=["']?stylesheet["']?[^>]*>`)
var href = regexp.MustCompile(`\bhref=(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)

// stylesheetBasePath finds the site root from the generated stylesheet URL.
func stylesheetBasePath(html string) string {
	basePath := "/"
	for _, tag := range stylesheet.FindAllString(html, -1) {
		match := href.FindStringSubmatch(tag)
		if match == nil {
			continue
		}
		parsed, err := url.Parse(match[1] + match[2] + match[3])
		if err != nil {
			continue
		}
		path := parsed.Path
		if index := strings.LastIndex(path, "/generated/"); index >= 0 {
			path = path[:index]
		}
		basePath = path + "/"
	}
	return basePath
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	html, err := os.ReadFile(filepath.Join(public, "index.html"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	basePath := stylesheetBasePath(string(html))
	files := http.FileServer(http.Dir(public))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, basePath) {
			http.NotFound(w, r)
			return
		}
		inner := r.Clone(r.Context())
		inner.URL.Path = "/" + r.URL.Path[len(basePath):]
		inner.URL.RawPath = ""
		files.ServeHTTP(w, inner)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	defer server.Close()
	origin = "http://" + listener.Addr().String()
	baseURL = origin + basePath

	pw, err := playwright.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer pw.Stop()
	browser, err = pw.Chromium.Launch()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer browser.Close()
	fmt.Printf("Testing production site: %s\n", baseURL)
	return m.Run()
}

type session struct {
	t         *testing.T
	context   playwright.BrowserContext
	page      playwright.Page
	inventory object
	rows      []object

	mu       *sync.Mutex
	errors   []string
	external []string
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// result carries a Playwright return value until a test can check its error.
type result[T any] struct {
	value T
	err   error
}

func get[T any](value T, err error) result[T] { return result[T]{value, err} }

func (r result[T]) must(t *testing.T) T {
	t.Helper()
	ok(t, r.err)
	return r.value
}

func setUp(t *testing.T) *session {
	s := &session{t: t, mu: &sync.Mutex{}}
	s.context = get(browser.NewContext(playwright.BrowserNewContextOptions{
		Viewport: &playwright.Size{Width: 1440, Height: 1000},
	})).must(t)
	ok(t, s.context.Tracing().Start(playwright.TracingStartOptions{
		Screenshots: playwright.Bool(true), Snapshots: playwright.Bool(true), Sources: playwright.Bool(true),
	}))
	s.page = get(s.context.NewPage()).must(t)
	s.page.OnPageError(func(err error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.errors = append(s.errors, err.Error())
	})
	s.page.OnRequest(func(request playwright.Request) {
		if u := request.URL(); strings.HasPrefix(u, "http") && !strings.HasPrefix(u, origin+"/") {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.external = append(s.external, u)
		}
	})
	s.page.OnResponse(func(response playwright.Response) {
		if response.Status() >= 400 {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.errors = append(s.errors, fmt.Sprintf("%d: %s", response.Status(), response.URL()))
		}
	})
	t.Cleanup(s.tearDown)
	get(s.page.Goto(baseURL + "?compare=all")).must(t)
	var context object
	ok(t, inventory.Decode([]byte(get(s.page.Locator("#inventory").TextContent()).must(t)), &context))
	s.inventory = context["inventory"].(object)
	for _, row := range context["rows"].([]any) {
		s.rows = append(s.rows, row.(object))
	}
	s.openSidebar()
	return s
}

func (s *session) tearDown() {
	t := s.t
	s.mu.Lock()
	errors, external := s.errors, s.external
	s.mu.Unlock()
	if len(errors) > 0 {
		t.Errorf("JavaScript or asset errors: %q", errors)
	}
	if len(external) > 0 {
		t.Errorf("Browsing the dashboard must not require external services: %q", external)
	}
	if t.Failed() {
		if err := os.MkdirAll(results, 0o755); err != nil {
			t.Error(err)
		}
		name := strings.ReplaceAll(t.Name(), "/", "_")
		if _, err := s.page.Screenshot(playwright.PageScreenshotOptions{
			Path: playwright.String(filepath.Join(results, name+".png")), FullPage: playwright.Bool(true),
		}); err != nil {
			t.Error(err)
		}
		if err := s.context.Tracing().Stop(filepath.Join(results, name+".zip")); err != nil {
			t.Error(err)
		}
	} else if err := s.context.Tracing().Stop(); err != nil {
		t.Error(err)
	}
	if err := s.context.Close(); err != nil {
		t.Error(err)
	}
}

func (s *session) openSidebar() {
	s.t.Helper()
	if get(s.page.Locator("#package-sidebar").IsHidden()).must(s.t) {
		ok(s.t, s.page.Locator("#sidebar-toggle").Click())
	}
}

func (s *session) closeSidebar() {
	s.t.Helper()
	if get(s.page.Locator("#package-sidebar").IsVisible()).must(s.t) {
		ok(s.t, s.page.Locator("#sidebar-toggle").Click())
	}
}

func (s *session) query() url.Values {
	s.t.Helper()
	return get(url.Parse(s.page.URL())).must(s.t).Query()
}

func (s *session) fragment() string {
	s.t.Helper()
	return get(url.Parse(s.page.URL())).must(s.t).Fragment
}

func (s *session) visibleRows() playwright.Locator {
	return s.page.Locator("#package-rows tr:visible")
}

func (s *session) locator(selector string) playwright.Locator {
	return s.page.Locator(selector)
}

// selectOption matches by value or label, like Playwright's default.
func selectOption(t *testing.T, locator playwright.Locator, value string, force bool) {
	t.Helper()
	options := playwright.LocatorSelectOptionOptions{}
	if force {
		options.Force = playwright.Bool(true)
	}
	get(locator.SelectOption(playwright.SelectOptionValues{ValuesOrLabels: &[]string{value}}, options)).must(t)
}

func (s *session) evaluate(expression string, arg ...any) any {
	s.t.Helper()
	return get(s.page.Evaluate(expression, arg...)).must(s.t)
}

func (s *session) assertTrue(expression string) {
	s.t.Helper()
	if s.evaluate(expression) != true {
		s.t.Fatalf("expected true: %s", expression)
	}
}

// countRows counts table rows the page should show for a predicate.
func (s *session) countRows(keep func(object) bool) int {
	count := 0
	for _, row := range s.rows {
		if keep(row) {
			count++
		}
	}
	return count
}

func (s *session) packageByID(id string) object {
	for _, item := range s.inventory["packages"].([]any) {
		if item.(object)["id"] == id {
			return item.(object)
		}
	}
	s.t.Fatalf("package %s not found", id)
	return nil
}

// truthy follows Python truthiness for decoded JSON values.
func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case object:
		return len(v) > 0
	case interface{ String() string }:
		number, err := strconv.ParseFloat(v.String(), 64)
		return err != nil || number != 0
	}
	return true
}

func contains(value any, item string) bool {
	switch v := value.(type) {
	case []any:
		for _, element := range v {
			if element == item {
				return true
			}
		}
	case object:
		_, found := v[item]
		return found
	}
	return false
}

func integer(t *testing.T, value any) int64 {
	t.Helper()
	text := fmt.Sprint(value)
	if number, err := strconv.ParseInt(text, 10, 64); err == nil {
		return number
	}
	number := get(strconv.ParseFloat(text, 64)).must(t)
	return int64(number)
}

// quote encodes like json.dumps, minus its ASCII escaping, for set keys and CSS strings.
func quote(t *testing.T, value any) string {
	t.Helper()
	return strings.TrimSpace(string(get(inventory.Encode(value, false)).must(t)))
}

func key(t *testing.T, values ...any) string {
	t.Helper()
	return quote(t, values)
}

func selected(row object) bool   { return truthy(row["selectedProfiles"]) && !truthy(row["historical"]) }
func historical(row object) bool { return truthy(row["historical"]) }

// copyTree copies a directory, following symlinks and skipping __pycache__.
func copyTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == "__pycache__" {
			return filepath.SkipDir
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destination, data, 0o644)
	})
}

func TestHistoryAndDuplicateFixture(t *testing.T) {
	s := setUp(t)
	// Build a separate site from controlled changes; never alter real inventory.
	previous := inventory.DeepCopy(s.inventory)
	previous["revision"] = strings.Repeat("b", 40)
	current := inventory.DeepCopy(s.inventory)
	var kept []any
	packages := object{}
	for _, item := range current["packages"].([]any) {
		if item.(object)["id"] != "bitwarden" {
			kept = append(kept, item)
			packages[item.(object)["id"].(string)] = item
		}
	}
	current["packages"] = kept
	ghostty := packages["ghostty"].(object)["installations"].(object)
	ghostty["darwin"] = append(ghostty["darwin"].([]any), inventory.DeepCopy(ghostty["linux-gui"].([]any)[0]))
	for _, item := range previous["packages"].([]any) {
		if item.(object)["id"] == "git" {
			item.(object)["installations"].(object)["darwin"].([]any)[0].(object)["version"] = "fixture-old"
			break
		}
	}
	data := inventory.Analyze(current, previous, "")
	source := t.TempDir()
	for _, name := range []string{"assets", "layouts", "features", "data"} {
		ok(t, copyTree(filepath.Join(dashboard, name), filepath.Join(source, name)))
	}
	ok(t, copyTree(filepath.Join(dashboard, ".tools/icons"), filepath.Join(source, ".tools/icons")))
	ok(t, copyTree(filepath.Join(dashboard, "hugo.toml"), filepath.Join(source, "hugo.toml")))
	ok(t, os.WriteFile(filepath.Join(source, "data/inventory.json"), get(inventory.Encode(data, false)).must(t), 0o644))
	if output, err := exec.Command("hugo", "--source", source, "--baseURL", baseURL, "--minify").CombinedOutput(); err != nil {
		t.Fatalf("hugo: %v\n%s", err, output)
	}
	basePath := get(url.Parse(baseURL)).must(t).Path
	ok(t, s.page.Route(origin+"/**", func(route playwright.Route) {
		parsed, err := url.Parse(route.Request().URL())
		if err != nil {
			t.Error(err)
			return
		}
		relative := parsed.Path[len(basePath):]
		if relative == "" {
			relative = "index.html"
		}
		path := filepath.Join(source, "public", relative)
		contentType := mime.TypeByExtension(filepath.Ext(path))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		if err := route.Fulfill(playwright.RouteFulfillOptions{Path: &path, ContentType: &contentType}); err != nil {
			t.Error(err)
		}
	}))
	get(s.page.Goto(baseURL + "?compare=changed")).must(t)
	removed := s.locator(`tr[data-package="bitwarden"]`)
	detail := s.locator("#detail-content")
	ok(t, expect.Locator(removed).ToBeVisible())
	ok(t, expect.Locator(removed).ToContainText("削除"))
	s.closeSidebar()
	ok(t, removed.Locator(".package-detail").Click())
	ok(t, expect.Locator(detail).ToContainText("現在: なし"))
	link := get(s.locator(`#detail-content a[href*="/blob/"]`).First().GetAttribute("href")).must(t)
	if want := "/blob/" + strings.Repeat("b", 40) + "/"; !strings.Contains(link, want) {
		t.Fatalf("%q does not contain %q", link, want)
	}
	ok(t, s.page.Keyboard().Press("Escape"))
	s.closeSidebar()
	ok(t, s.locator(`tr[data-package="git"] button[data-profile="darwin"]`).First().Click())
	ok(t, expect.Locator(detail).ToContainText("fixture-old"))
	ok(t, expect.Locator(detail).ToContainText("バージョン変更"))
	ok(t, s.page.Keyboard().Press("Escape"))
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "all", true)
	ok(t, expect.Locator(removed).ToBeHidden())
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "duplicates", true)
	s.openSidebar()
	ok(t, s.locator("#search").Fill("ghostty"))
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(2))
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "linux-gui", false)
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(0))
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "darwin", false)
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(2))
	s.closeSidebar()
	ok(t, s.locator(`tr[data-package="ghostty"][data-provider="homebrew"] .package-detail`).Click())
	ok(t, expect.Locator(detail).ToContainText("異なる実体が複数"))
	ok(t, s.page.Keyboard().Press("Escape"))
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "selected", true)
	ok(t, expect.Locator(removed).ToBeHidden())
}

func TestBulkInstallCommandsCopyDirectly(t *testing.T) {
	s := setUp(t)
	ok(t, s.context.GrantPermissions([]string{"clipboard-read", "clipboard-write"},
		playwright.BrowserContextGrantPermissionsOptions{Origin: &origin}))
	section := s.locator("aside [data-setup]")
	ok(t, expect.Locator(section).ToBeVisible())
	prefix := "curl -fsSL https://raw.githubusercontent.com/micanis/dotfiles/main/bootstrap/install.sh | "
	for _, c := range []struct{ profile, suffix string }{
		{"darwin", "sh"}, {"linux-gui", "sh -s -- linux-gui"}, {"linux-headless", "sh -s -- linux-headless"},
	} {
		t.Run(c.profile, func(t *testing.T) {
			row := section.Locator(fmt.Sprintf(`[data-setup-profile="%s"]`, c.profile))
			ok(t, row.Locator("[data-copy]").Click())
			ok(t, expect.Locator(row.Locator(`[role="status"]`)).ToHaveText("コピーしました"))
			if got := get(s.page.Evaluate("navigator.clipboard.readText()")).must(t); got != prefix+c.suffix {
				t.Fatalf("clipboard = %q, want %q", got, prefix+c.suffix)
			}
		})
	}
	ok(t, expect.Locator(section).ToContainText("NixOS"))
	ok(t, expect.Locator(section).ToContainText("未対応"))
	ok(t, expect.Locator(section.Locator("[data-copy]")).ToHaveCount(3))
	s.closeSidebar()
	ok(t, s.locator(`tr[data-package="bat"] .package-detail`).First().Click())
	ok(t, expect.Locator(s.locator("#detail-content [data-copy-command]")).ToHaveCount(0))
}

func TestMobileBulkInstallCommands(t *testing.T) {
	s := setUp(t)
	ok(t, s.page.SetViewportSize(390, 844))
	ok(t, s.locator("footer details > summary").Filter(playwright.LocatorFilterOptions{HasText: "一括インストール"}).Click())
	section := s.locator("footer [data-setup]")
	row := section.Locator(`[data-setup-profile="linux-gui"]`)
	ok(t, row.Locator("summary").Click())
	ok(t, expect.Locator(row.Locator("[data-copy-command]")).ToContainText("| sh -s -- linux-gui"))
	s.assertTrue("document.documentElement.scrollWidth <= innerWidth")
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("all"))
}

func TestClipboardDeniedLeavesCommandSelectable(t *testing.T) {
	s := setUp(t)
	s.evaluate("Object.defineProperty(navigator, 'clipboard', {value: {writeText: async () => {throw new Error('denied')}}})")
	row := s.locator(`aside [data-setup-profile="darwin"]`)
	ok(t, row.Locator("[data-copy]").Click())
	ok(t, expect.Locator(row.Locator(`[role="status"]`)).ToContainText("手動でコピー"))
	ok(t, expect.Locator(row.Locator("[data-copy-command]")).ToBeVisible())
	selection := s.evaluate("getSelection().toString()")
	if command := get(row.Locator("[data-copy-command]").TextContent()).must(t); selection != command {
		t.Fatalf("selection = %q, want %q", selection, command)
	}
}

func TestSidebarTogglePreservesFiltersAndSearchReopens(t *testing.T) {
	s := setUp(t)
	sidebar := s.locator("#package-sidebar")
	toggle := s.locator("#sidebar-toggle")
	table := s.locator("#package-table")
	selectOption(t, s.locator("#environment"), "linux-gui", false)
	width := get(table.BoundingBox()).must(t).Width
	if x, want := get(sidebar.BoundingBox()).must(t).X, get(table.BoundingBox()).must(t).X; x != want {
		t.Fatalf("sidebar x = %v, want %v", x, want)
	}
	ok(t, toggle.Click())
	ok(t, expect.Locator(sidebar).ToBeHidden())
	ok(t, expect.Locator(toggle).ToHaveAttribute("aria-expanded", "false"))
	if got := get(table.BoundingBox()).must(t).Width; got != width {
		t.Fatalf("table width = %v, want %v", got, width)
	}
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("linux-gui"))
	get(s.page.Reload()).must(t)
	ok(t, expect.Locator(sidebar).ToBeHidden())
	ok(t, s.page.Keyboard().Press("/"))
	ok(t, expect.Locator(sidebar).ToBeVisible())
	ok(t, expect.Locator(s.locator("#search")).ToBeFocused())
	ok(t, expect.Locator(toggle).ToHaveAttribute("aria-expanded", "true"))
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("linux-gui"))
	ok(t, s.page.Keyboard().Press("Escape"))
	ok(t, expect.Locator(sidebar).ToBeHidden())
	ok(t, expect.Locator(toggle).ToBeFocused())
	ok(t, s.page.SetViewportSize(390, 844))
	ok(t, toggle.Click())
	ok(t, expect.Locator(sidebar).ToBeVisible())
	ok(t, toggle.Click())
	ok(t, expect.Locator(sidebar).ToBeHidden())
	s.assertTrue("document.documentElement.scrollWidth <= innerWidth")
}

func TestStrongGlassAndHiddenScrollbar(t *testing.T) {
	s := setUp(t)
	backdrop := fmt.Sprint(get(s.locator("#package-sidebar").Evaluate("element => getComputedStyle(element).backdropFilter", nil)).must(t))
	for _, want := range []string{"blur(20px)", "saturate(1.8)"} {
		if !strings.Contains(backdrop, want) {
			t.Fatalf("%q does not contain %q", backdrop, want)
		}
	}
	if got := get(s.locator("#package-table").Evaluate("element => getComputedStyle(element).scrollbarWidth", nil)).must(t); got != "none" {
		t.Fatalf("scrollbarWidth = %v", got)
	}
	s.closeSidebar()
	ok(t, s.locator("#package-table").Hover())
	ok(t, s.page.Mouse().Wheel(0, 500))
	get(s.page.WaitForFunction("document.querySelector('#package-table').scrollTop > 0", nil)).must(t)
}

func button(navigation playwright.Locator, name string) playwright.Locator {
	return navigation.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: name, Exact: playwright.Bool(true)})
}

func TestSidebarNavigationAndResponsiveState(t *testing.T) {
	s := setUp(t)
	navigation := s.page.GetByRole("navigation", playwright.PageGetByRoleOptions{Name: "表示対象"})
	ok(t, expect.Locator(navigation).ToBeVisible())
	ok(t, button(navigation, "重複候補").Click())
	ok(t, expect.Locator(button(navigation, "重複候補")).ToHaveAttribute("aria-pressed", "true"))
	if got := s.query()["compare"]; !reflect.DeepEqual(got, []string{"duplicates"}) {
		t.Fatalf("compare = %q", got)
	}
	ok(t, s.page.SetViewportSize(390, 844))
	ok(t, expect.Locator(navigation).ToBeHidden())
	ok(t, expect.Locator(s.locator("#comparison")).ToHaveValue("duplicates"))
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "selected", false)
	ok(t, s.page.SetViewportSize(1440, 1000))
	ok(t, expect.Locator(button(navigation, "自分で選んだもの")).ToHaveAttribute("aria-pressed", "true"))
	get(s.page.GoBack()).must(t)
	ok(t, expect.Locator(button(navigation, "重複候補")).ToHaveAttribute("aria-pressed", "true"))
}

func TestSelectedAndAutomaticViews(t *testing.T) {
	s := setUp(t)
	get(s.page.Goto(baseURL)).must(t)
	ok(t, expect.Locator(s.locator("#comparison")).ToHaveValue("selected"))
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(s.countRows(selected)))
	ok(t, expect.Locator(s.locator(`tr[data-package="git"]`).First()).ToBeVisible())
	ok(t, expect.Locator(s.locator(`tr[data-package="hm-session-vars.sh"]:visible`)).ToHaveCount(0))
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "automatic", true)
	ok(t, expect.Locator(s.locator(`tr[data-package="hm-session-vars.sh"]`).First()).ToBeVisible())
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "darwin", false)
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(s.countRows(func(row object) bool {
		return contains(row["automaticProfiles"], "darwin") && !historical(row)
	})))
}

func TestChangesAndDuplicatesViews(t *testing.T) {
	s := setUp(t)
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "changed", true)
	ok(t, expect.Locator(s.locator("#comparison-note")).ToBeVisible())
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(s.countRows(func(row object) bool {
		return truthy(row["changedProfiles"])
	})))
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "duplicates", true)
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(s.countRows(func(row object) bool {
		return truthy(row["duplicateProfiles"]) && !historical(row)
	})))
	ok(t, expect.Locator(s.locator(`tr[data-package="ghostty"]:visible`)).ToHaveCount(0))
}

func TestStaticIconsAndInitialTable(t *testing.T) {
	s := setUp(t)
	ok(t, expect.Locator(s.locator("svg[data-icon]")).ToHaveCount(3))
	ok(t, expect.Locator(s.locator("i[data-lucide], #lucide-icons")).ToHaveCount(0))
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(len(s.rows)))
	ok(t, expect.Locator(s.locator(".environment-card")).ToHaveCount(0))
	ok(t, expect.Locator(s.page.GetByRole("complementary", playwright.PageGetByRoleOptions{Name: "パッケージの絞り込み"})).ToHaveCount(1))
	if y := get(s.locator("#package-rows tr").First().BoundingBox()).must(t).Y; y >= 200 {
		t.Fatalf("first row y = %v, want < 200", y)
	}
}

func TestControlsAndDetailsHaveNoRoundedCorners(t *testing.T) {
	s := setUp(t)
	for _, selector := range []string{".input", ".select", ".badge", ".kbd", ".package-detail"} {
		t.Run(selector, func(t *testing.T) {
			square := get(s.locator(selector).First().Evaluate(
				"element => ['borderTopLeftRadius', 'borderTopRightRadius', 'borderBottomLeftRadius', 'borderBottomRightRadius'].every(key => getComputedStyle(element)[key] === '0px')", nil)).must(t)
			if square != true {
				t.Fatalf("%s has rounded corners", selector)
			}
		})
	}
	s.closeSidebar()
	ok(t, s.locator(`tr[data-package="ghostty"][data-provider="homebrew"] .package-detail`).Click())
	if got := get(s.locator("#package-detail .modal-box").Evaluate("element => getComputedStyle(element).borderRadius", nil)).must(t); got != "0px" {
		t.Fatalf("modal borderRadius = %v", got)
	}
}

func TestDeepLinkReloadAndReset(t *testing.T) {
	s := setUp(t)
	s.openSidebar()
	get(s.page.Goto(baseURL + "?env=linux-gui&source=official-binary&q=codex&compare=common&keep=1#packages")).must(t)
	for _, c := range [][2]string{{"environment", "linux-gui"}, {"provider", "official-binary"},
		{"search", "codex"}, {"comparison", "common"}} {
		ok(t, expect.Locator(s.locator("#"+c[0])).ToHaveValue(c[1]))
	}
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(1))
	get(s.page.Reload()).must(t)
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(1))
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("linux-gui"))
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "darwin", false)
	ok(t, expect.Locator(s.locator("#empty-state")).ToBeVisible())
	ok(t, s.locator("#reset").Click())
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(s.countRows(selected)))
	if got := s.query(); !reflect.DeepEqual(got, url.Values{"keep": {"1"}}) {
		t.Fatalf("query = %v", got)
	}
	if got := s.fragment(); got != "packages" {
		t.Fatalf("fragment = %q", got)
	}
}

func TestBackAndForwardRestoreFilters(t *testing.T) {
	s := setUp(t)
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "linux-gui", false)
	s.openSidebar()
	selectOption(t, s.locator("#provider"), "nixpkgs", false)
	get(s.page.GoBack()).must(t)
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("linux-gui"))
	ok(t, expect.Locator(s.locator("#provider")).ToHaveValue("all"))
	get(s.page.GoForward()).must(t)
	ok(t, expect.Locator(s.locator("#provider")).ToHaveValue("nixpkgs"))
	if got := s.query()["source"]; !reflect.DeepEqual(got, []string{"nixpkgs"}) {
		t.Fatalf("source = %q", got)
	}
}

func TestSearchEncodingAndHistory(t *testing.T) {
	s := setUp(t)
	before := s.evaluate("history.length")
	s.openSidebar()
	ok(t, s.locator("#search").Fill("a&b + 日本語"))
	if got := s.query()["q"]; !reflect.DeepEqual(got, []string{"a&b + 日本語"}) {
		t.Fatalf("q = %q", got)
	}
	if after := s.evaluate("history.length"); after != before {
		t.Fatalf("history.length = %v, want %v", after, before)
	}
	get(s.page.Reload()).must(t)
	ok(t, expect.Locator(s.locator("#search")).ToHaveValue("a&b + 日本語"))
}

func TestInvalidURLValuesAreNormalized(t *testing.T) {
	s := setUp(t)
	get(s.page.Goto(baseURL + "?env=unknown&source=unknown&compare=unknown&keep=yes")).must(t)
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("all"))
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(s.countRows(selected)))
	if got := s.query(); !reflect.DeepEqual(got, url.Values{"keep": {"yes"}}) {
		t.Fatalf("query = %v", got)
	}
}

func TestProviderMustMatchSelectedEnvironment(t *testing.T) {
	s := setUp(t)
	s.openSidebar()
	ok(t, s.locator("#search").Fill("codex"))
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "darwin", false)
	s.openSidebar()
	selectOption(t, s.locator("#provider"), "official-binary", false)
	ok(t, expect.Locator(s.locator("#empty-state")).ToBeVisible())
	s.openSidebar()
	selectOption(t, s.locator("#environment"), "linux-gui", false)
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(1))
	s.closeSidebar()
	ok(t, s.locator(`tr[data-package="codex"][data-provider="official-binary"] button[data-profile="linux-gui"]`).Click())
	ok(t, expect.Locator(s.locator("#package-detail")).ToBeVisible())
	link := get(s.locator("#detail-content a").First().GetAttribute("href")).must(t)
	if want := fmt.Sprintf("/blob/%v/modules/home/linux/default.nix", s.inventory["revision"]); !strings.Contains(link, want) {
		t.Fatalf("%q does not contain %q", link, want)
	}
}

func TestCommonAndDifferentPackages(t *testing.T) {
	s := setUp(t)
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "common", true)
	ok(t, expect.Locator(s.locator(`tr[data-package="git"]`).First()).ToBeVisible())
	ok(t, expect.Locator(s.locator(`tr[data-package="ghostty"]:visible`)).ToHaveCount(0))
	s.openSidebar()
	selectOption(t, s.locator("#comparison"), "different", true)
	ok(t, expect.Locator(s.locator(`tr[data-package="ghostty"]:visible`)).ToHaveCount(2))
	ok(t, expect.Locator(s.locator(`tr[data-package="codex"]:visible`)).ToHaveCount(2))
}

func TestKeyboardAndDialogFocus(t *testing.T) {
	s := setUp(t)
	ok(t, s.page.Keyboard().Press("/"))
	ok(t, expect.Locator(s.locator("#search")).ToBeFocused())
	s.openSidebar()
	ok(t, s.locator("#search").Fill("ghostty"))
	detail := s.locator(`tr[data-package="ghostty"][data-provider="homebrew"] .package-detail`)
	s.closeSidebar()
	ok(t, detail.Focus())
	ok(t, s.page.Keyboard().Press("Enter"))
	ok(t, expect.Locator(s.locator("#package-detail")).ToBeVisible())
	ok(t, s.page.Keyboard().Press("Escape"))
	ok(t, expect.Locator(s.locator("#package-detail")).ToBeHidden())
	ok(t, expect.Locator(detail).ToBeFocused())
}

func TestMobileListNeedsNoHorizontalScroll(t *testing.T) {
	s := setUp(t)
	ok(t, s.page.SetViewportSize(390, 844))
	s.assertTrue("document.documentElement.scrollWidth <= innerWidth")
	region := s.page.GetByRole("region", playwright.PageGetByRoleOptions{Name: "パッケージ一覧"})
	if fits := get(region.Evaluate("element => element.scrollWidth <= element.clientWidth + 1", nil)).must(t); fits != true {
		t.Fatal("package list scrolls horizontally")
	}
	if y := get(s.visibleRows().First().BoundingBox()).must(t).Y; y >= 300 {
		t.Fatalf("first row y = %v, want < 300", y)
	}
	if height := get(s.locator(`tr[data-package="bat"]`).First().BoundingBox()).must(t).Height; height > 100 {
		t.Fatalf("bat row height = %v, want <= 100", height)
	}
	s.openSidebar()
	ok(t, s.locator("#search").Fill("ghostty"))
	brew := s.locator(`tr[data-package="ghostty"][data-provider="homebrew"]`)
	ok(t, expect.Locator(brew.Locator("th .badge")).ToHaveText("Brew Cask"))
	ok(t, expect.Locator(brew.GetByRole("button", playwright.LocatorGetByRoleOptions{Name: "ghostty / macOS の詳細"})).ToBeVisible())
}

func TestSourcesAreGroupedWithoutLosingEnvironments(t *testing.T) {
	s := setUp(t)
	expected := map[string]bool{}
	for _, item := range s.inventory["packages"].([]any) {
		pkg := item.(object)
		for profile, installations := range pkg["installations"].(object) {
			for _, installation := range installations.([]any) {
				i := installation.(object)
				expected[key(t, pkg["id"], i["provider"], i["manager"], i["version"], profile)] = true
			}
		}
	}
	actual := map[string]bool{}
	keys := map[any]bool{}
	for _, row := range s.rows {
		for _, profile := range row["profiles"].([]any) {
			actual[key(t, row["packageId"], row["provider"], row["manager"], row["version"], profile)] = true
		}
		keys[row["key"]] = true
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("grouped sources differ:\nactual   %v\nexpected %v", actual, expected)
	}
	if len(keys) != len(s.rows) {
		t.Fatalf("%d unique row keys for %d rows", len(keys), len(s.rows))
	}
	var headers []string
	for _, header := range get(s.locator("thead [data-sort-label]").AllTextContents()).must(t) {
		headers = append(headers, strings.TrimSpace(header))
	}
	if want := []string{"パッケージ", "導入元", "バージョン", "容量目安", "対象環境"}; !reflect.DeepEqual(headers, want) {
		t.Fatalf("headers = %q, want %q", headers, want)
	}
	brew := s.locator(`tr[data-package="ghostty"][data-provider="homebrew"]`)
	nix := s.locator(`tr[data-package="ghostty"][data-provider="nixpkgs"]`)
	ok(t, expect.Locator(brew.Locator("button[data-profile]")).ToHaveCount(1))
	ok(t, expect.Locator(brew.Locator(`button[data-profile="darwin"]`)).ToHaveText("macOS"))
	ok(t, expect.Locator(nix.Locator("button[data-profile]")).ToHaveCount(1))
	ok(t, expect.Locator(nix.Locator(`button[data-profile="linux-gui"]`)).ToHaveText("Linux GUI"))
	codex := s.locator(`tr[data-package="codex"][data-provider="official-binary"]`)
	ok(t, expect.Locator(codex.Locator("button[data-profile]")).ToHaveCount(3))
}

func TestRouteDetailsDoNotMixProviders(t *testing.T) {
	s := setUp(t)
	s.openSidebar()
	ok(t, s.locator("#search").Fill("ghostty"))
	brew := s.locator(`tr[data-package="ghostty"][data-provider="homebrew"]`)
	headings := s.locator("#detail-content h3")
	s.closeSidebar()
	ok(t, brew.Locator(".package-detail").Click())
	ok(t, expect.Locator(s.locator("#detail-profile")).ToContainText("Brew Cask"))
	ok(t, expect.Locator(headings).ToHaveCount(1))
	ok(t, expect.Locator(headings).ToContainText("macOS"))
	ok(t, s.page.Keyboard().Press("Escape"))
	s.closeSidebar()
	ok(t, s.locator(`tr[data-package="ghostty"][data-provider="nixpkgs"] .package-detail`).Click())
	ok(t, expect.Locator(s.locator("#detail-profile")).ToContainText("nixpkgs"))
	ok(t, expect.Locator(headings).ToHaveCount(1))
	ok(t, expect.Locator(headings).ToContainText("Linux GUI"))
}

func TestRouteDetailsPreserveAllScopes(t *testing.T) {
	s := setUp(t)
	row := s.locator(`tr[data-package="bash-interactive"][data-provider="nixpkgs"]`).First()
	s.closeSidebar()
	ok(t, row.Locator(`button[data-profile="darwin"]`).Click())
	ok(t, expect.Locator(s.locator("#detail-content h3")).ToHaveCount(2))
	ok(t, expect.Locator(s.locator("#detail-content")).ToContainText("ユーザー環境"))
	ok(t, expect.Locator(s.locator("#detail-content")).ToContainText("システム環境"))
}

func TestNoJavaScriptStillHasTableAndIcons(t *testing.T) {
	s := setUp(t)
	context := get(browser.NewContext(playwright.BrowserNewContextOptions{JavaScriptEnabled: playwright.Bool(false)})).must(t)
	defer context.Close()
	page := get(context.NewPage()).must(t)
	get(page.Goto(baseURL)).must(t)
	ok(t, expect.Locator(page.Locator("#package-rows tr")).ToHaveCount(len(s.rows)))
	ok(t, expect.Locator(page.Locator("svg[data-icon]")).ToHaveCount(3))
	ok(t, expect.Locator(page.Locator("noscript")).ToBeVisible())
}

func (s *session) assertSorted(key, direction string) {
	s.t.Helper()
	sorted := s.evaluate(`({ key, direction }) => {
          const values = [...document.querySelectorAll('#package-rows tr')]
            .filter(row => !row.hidden).map(row => ({
              name: row.querySelector('.package-detail').textContent.trim(),
              provider: row.children[1].textContent.trim(),
              version: row.dataset.version,
              size: row.dataset.size,
              environment: [...row.querySelectorAll('[data-profile]')].map(tag => tag.textContent.trim()).join(' / '),
            })[key]);
          const known = values.filter(value => value !== '');
          const missing = values.indexOf('');
          const missingLast = !['version', 'size'].includes(key) || missing === -1 || values.slice(missing).every(value => value === '');
          return missingLast && known.every((value, i) => i === 0 ||
            (key === 'size' ? Number(known[i - 1]) - Number(value) : known[i - 1].localeCompare(value, 'ja', { numeric: true, sensitivity: 'base' })) * (direction === 'asc' ? 1 : -1) <= 0);
        }`, map[string]any{"key": key, "direction": direction})
	if sorted != true {
		s.t.Fatalf("rows are not sorted by %s %s", key, direction)
	}
}

func TestEachHeaderTogglesAscendingAndDescending(t *testing.T) {
	s := setUp(t)
	for _, key := range []string{"name", "provider", "version", "size", "environment"} {
		t.Run(key, func(t *testing.T) {
			s := *s
			s.t = t
			sortButton := s.locator(fmt.Sprintf(`thead button[data-sort="%s"]`, key))
			first, second := "asc", "desc"
			if key == "name" {
				first, second = "desc", "asc"
			}
			for _, direction := range []string{first, second} {
				s.closeSidebar()
				ok(t, sortButton.Click())
				header := s.locator(fmt.Sprintf(`thead th:has(button[data-sort="%s"])`, key))
				aria := map[string]string{"asc": "ascending", "desc": "descending"}[direction]
				ok(t, expect.Locator(header).ToHaveAttribute("aria-sort", aria))
				ok(t, expect.Locator(s.locator(`thead th[aria-sort="none"]`)).ToHaveCount(4))
				s.assertSorted(key, direction)
				ok(t, expect.Locator(s.visibleRows()).ToHaveCount(len(s.rows)))
			}
		})
	}
}

func TestSortURLReloadAndHistoryPreserveFilters(t *testing.T) {
	s := setUp(t)
	version := s.locator(`thead th:has(button[data-sort="version"])`)
	get(s.page.Goto(baseURL + "?q=codex&env=linux-gui&source=official-binary&keep=1#packages")).must(t)
	ok(t, s.locator(`thead button[data-sort="version"]`).Click())
	ok(t, s.locator(`thead button[data-sort="version"]`).Click())
	query := s.query()
	for name, want := range map[string]string{"sort": "version", "order": "desc", "keep": "1"} {
		if got := query[name]; !reflect.DeepEqual(got, []string{want}) {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if got := s.fragment(); got != "packages" {
		t.Fatalf("fragment = %q", got)
	}
	get(s.page.Reload()).must(t)
	ok(t, expect.Locator(version).ToHaveAttribute("aria-sort", "descending"))
	ok(t, expect.Locator(s.locator("#search")).ToHaveValue("codex"))
	ok(t, expect.Locator(s.locator("#provider")).ToHaveValue("official-binary"))
	ok(t, expect.Locator(s.locator("#environment")).ToHaveValue("linux-gui"))
	ok(t, expect.Locator(s.visibleRows()).ToHaveCount(1))
	get(s.page.GoBack()).must(t)
	ok(t, expect.Locator(version).ToHaveAttribute("aria-sort", "ascending"))
	get(s.page.GoForward()).must(t)
	ok(t, expect.Locator(version).ToHaveAttribute("aria-sort", "descending"))
}

func TestInvalidSortURLIsNormalized(t *testing.T) {
	s := setUp(t)
	get(s.page.Goto(baseURL + "?sort=unknown&order=unknown&keep=yes")).must(t)
	if got := s.query(); !reflect.DeepEqual(got, url.Values{"keep": {"yes"}}) {
		t.Fatalf("query = %v", got)
	}
	ok(t, expect.Locator(s.locator(`thead th:has(button[data-sort="name"])`)).ToHaveAttribute("aria-sort", "ascending"))
}

func TestSortControlsWorkOnMobile(t *testing.T) {
	s := setUp(t)
	ok(t, s.page.SetViewportSize(390, 844))
	s.openSidebar()
	selectOption(t, s.locator("#sort-key"), "provider", false)
	s.assertSorted("provider", "asc")
	s.openSidebar()
	ok(t, s.locator("#sort-direction").Click())
	s.assertSorted("provider", "desc")
	s.assertTrue("document.documentElement.scrollWidth <= innerWidth")
	ok(t, s.page.SetViewportSize(1440, 1000))
	ok(t, expect.Locator(s.locator(`thead th:has(button[data-sort="provider"])`)).ToHaveAttribute("aria-sort", "descending"))
}

func TestHeaderSortWorksWithKeyboard(t *testing.T) {
	s := setUp(t)
	sortButton := s.locator(`thead button[data-sort="name"]`)
	s.closeSidebar()
	ok(t, sortButton.Focus())
	ok(t, s.page.Keyboard().Press("Enter"))
	s.assertSorted("name", "desc")
	ok(t, s.page.Keyboard().Press("Space"))
	s.assertSorted("name", "asc")
}

func TestSizeSummaryMatchesEnvironmentMetadata(t *testing.T) {
	s := setUp(t)
	expected := map[string]string{}
	for _, row := range s.rows {
		var entries []object
		for _, profile := range row["profiles"].([]any) {
			installations := s.packageByID(row["packageId"].(string))["installations"].(object)
			for _, item := range installations[profile.(string)].([]any) {
				i := item.(object)
				if reflect.DeepEqual([]any{i["provider"], i["manager"], i["version"]},
					[]any{row["provider"], row["manager"], row["version"]}) {
					entries = append(entries, i)
				}
			}
		}
		var values []int64
		for _, item := range entries {
			if size := item["size"].(object); size["status"] == "available" {
				values = append(values, integer(t, size["closureBytes"]))
			}
		}
		size := row["size"].(object)
		t.Run(fmt.Sprintf("%v/%v", row["name"], row["provider"]), func(t *testing.T) {
			if got := integer(t, size["known"]); got != int64(len(values)) {
				t.Fatalf("known = %d, want %d", got, len(values))
			}
			if got := integer(t, size["total"]); got != int64(len(entries)) {
				t.Fatalf("total = %d, want %d", got, len(entries))
			}
			if len(values) > 0 {
				low, high := values[0], values[0]
				for _, value := range values {
					low, high = min(low, value), max(high, value)
				}
				if got := integer(t, size["minBytes"]); got != low {
					t.Fatalf("minBytes = %d, want %d", got, low)
				}
				if got := integer(t, size["maxBytes"]); got != high {
					t.Fatalf("maxBytes = %d, want %d", got, high)
				}
			}
		})
		expected[row["key"].(string)] = ""
		if truthy(size["known"]) {
			expected[row["key"].(string)] = strconv.FormatInt(integer(t, size["maxBytes"]), 10)
		}
	}
	rendered := map[string]string{}
	for row, size := range get(s.locator("#package-rows tr").EvaluateAll(
		"rows => Object.fromEntries(rows.map(row => [row.dataset.row, row.dataset.size]))")).must(t).(map[string]any) {
		rendered[row] = fmt.Sprint(size)
	}
	if !reflect.DeepEqual(rendered, expected) {
		t.Fatalf("rendered sizes differ:\nrendered %v\nexpected %v", rendered, expected)
	}
}

func TestUnmeasuredSourceDoesNotShowZeroSize(t *testing.T) {
	s := setUp(t)
	row := s.locator(`tr[data-package="bitwarden"][data-provider="homebrew"]`)
	ok(t, expect.Locator(row.Locator("td").Nth(2)).ToHaveText("対象外"))
	ok(t, expect.Locator(row).ToHaveAttribute("data-size", ""))
	s.closeSidebar()
	ok(t, row.Locator(".package-detail").Click())
	ok(t, expect.Locator(s.locator("#detail-content")).ToContainText("Nix 以外の導入元"))
}

func TestMissingSizeExplainsTheReason(t *testing.T) {
	s := setUp(t)
	reasons := get(inventory.ReadJSON(filepath.Join(dashboard, "features/inventory/data/size_reasons.json"))).must(t)
	for _, row := range s.rows {
		size := row["size"].(object)
		if truthy(size["known"]) || !truthy(size["supported"]) {
			continue
		}
		t.Run(fmt.Sprintf("%v/%v", row["name"], row["provider"]), func(t *testing.T) {
			category, found := reasons["providers"].(object)[row["provider"].(string)]
			if !found {
				category = "unknown"
			}
			reason := reasons["reasons"].(object)[category.(string)].(object)
			cell := s.locator(fmt.Sprintf("#package-rows tr[data-row=%s] td", quote(t, row["key"]))).Nth(2)
			ok(t, expect.Locator(cell).ToHaveText(reason["label"]))
		})
	}
}

func TestSizeSortDeepLinkAndEnvironmentDetail(t *testing.T) {
	s := setUp(t)
	get(s.page.Goto(baseURL + "?sort=size&order=desc")).must(t)
	s.assertSorted("size", "desc")
	ok(t, expect.Locator(s.locator(`thead th:has(button[data-sort="size"])`)).ToHaveAttribute("aria-sort", "descending"))
	s.openSidebar()
	ok(t, s.locator("#search").Fill("bat"))
	row := s.locator(`tr[data-package="bat"]`).First()
	detail := s.locator("#detail-content")
	s.closeSidebar()
	ok(t, row.Locator(`button[data-profile="darwin"]`).Click())
	ok(t, expect.Locator(detail).ToContainText("依存込み目安"))
	data := s.packageByID("bat")["installations"].(object)["darwin"].([]any)[0].(object)["size"].(object)
	if data["status"] == "available" {
		ok(t, expect.Locator(detail).ToContainText("主出力"))
		ok(t, expect.Locator(detail).ToContainText("容量の取得元"))
	}
}

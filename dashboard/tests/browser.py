"""Run against the production build, including its GitHub Pages subpath."""
import copy
import mimetypes
import shutil
import subprocess
import sys
import tempfile
from functools import partial
from html.parser import HTMLParser
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
from threading import Thread
import unittest
from urllib.parse import parse_qs, urlsplit, urlunsplit

from playwright.sync_api import expect, sync_playwright

DASHBOARD = Path(__file__).resolve().parents[1]
PUBLIC = DASHBOARD / "public"
RESULTS = DASHBOARD / "test-results"


class StylesheetPath(HTMLParser):
    base_path = "/"

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == "link" and attrs.get("rel") == "stylesheet":
            path = urlsplit(attrs["href"]).path
            self.base_path = path.rsplit("/generated/", 1)[0] + "/"


class DashboardBrowser(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        parser = StylesheetPath()
        parser.feed((PUBLIC / "index.html").read_text())
        base_path = parser.base_path

        class Handler(SimpleHTTPRequestHandler):
            def do_GET(self):
                url = urlsplit(self.path)
                if not url.path.startswith(base_path):
                    self.send_error(404)
                    return
                self.path = urlunsplit(("", "", "/" + url.path[len(base_path):], url.query, ""))
                super().do_GET()

            def log_message(self, *_args):
                pass

        cls.server = ThreadingHTTPServer(("127.0.0.1", 0), partial(Handler, directory=str(PUBLIC)))
        cls.thread = Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()
        cls.origin = f"http://127.0.0.1:{cls.server.server_port}"
        cls.base_url = cls.origin + base_path
        cls.playwright = sync_playwright().start()
        try:
            cls.browser = cls.playwright.chromium.launch()
        except Exception:
            cls.playwright.stop()
            cls.server.shutdown()
            cls.server.server_close()
            raise
        print(f"Testing production site: {cls.base_url}", flush=True)

    @classmethod
    def tearDownClass(cls):
        cls.browser.close()
        cls.playwright.stop()
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join()

    def setUp(self):
        self.context = self.browser.new_context(viewport={"width": 1440, "height": 1000})
        self.context.tracing.start(screenshots=True, snapshots=True, sources=True)
        self.page = self.context.new_page()
        self.errors = []
        self.external = []
        self.page.on("pageerror", lambda error: self.errors.append(str(error)))
        self.page.on("request", lambda request: self.external.append(request.url)
                     if request.url.startswith("http") and not request.url.startswith(self.origin + "/") else None)
        self.page.on("response", lambda response: self.errors.append(f"{response.status}: {response.url}")
                     if response.status >= 400 else None)
        self.page.goto(self.base_url + "?compare=all")
        context = json.loads(self.page.locator("#inventory").text_content())
        self.inventory = context["inventory"]
        self.rows = context["rows"]
        self.open_sidebar()

    def tearDown(self):
        result = self._outcome.result
        failed = any(test is self for test, _ in result.errors + result.failures)
        try:
            self.assertEqual(self.errors, [], "JavaScript or asset errors")
            self.assertEqual(self.external, [], "Browsing the dashboard must not require external services")
        except AssertionError:
            failed = True
            raise
        finally:
            if failed:
                RESULTS.mkdir(exist_ok=True)
                name = self._testMethodName
                self.page.screenshot(path=str(RESULTS / f"{name}.png"), full_page=True)
                self.context.tracing.stop(path=str(RESULTS / f"{name}.zip"))
            else:
                self.context.tracing.stop()
            self.context.close()

    def open_sidebar(self):
        if self.page.locator('#package-sidebar').is_hidden():
            self.page.locator('#sidebar-toggle').click()

    def close_sidebar(self):
        if self.page.locator('#package-sidebar').is_visible():
            self.page.locator('#sidebar-toggle').click()

    def query(self):
        return parse_qs(urlsplit(self.page.url).query)

    def visible_rows(self):
        return self.page.locator("#package-rows tr:visible")

    def test_history_and_duplicate_fixture(self):
        # Build a separate site from controlled changes; never alter real inventory.
        sys.path.insert(0, str(DASHBOARD / 'features/inventory'))
        from audit import analyze
        previous = copy.deepcopy(self.inventory)
        previous['revision'] = 'b' * 40
        current = copy.deepcopy(self.inventory)
        current['packages'] = [p for p in current['packages'] if p['id'] != 'bitwarden']
        packages = {p['id']: p for p in current['packages']}
        ghostty = packages['ghostty']['installations']
        ghostty['darwin'].append(copy.deepcopy(ghostty['linux-gui'][0]))
        old_git = next(p for p in previous['packages'] if p['id'] == 'git')
        old_git['installations']['darwin'][0]['version'] = 'fixture-old'
        data = analyze(current, previous)
        with tempfile.TemporaryDirectory(prefix='dashboard-browser-') as directory:
            source = Path(directory)
            for name in ['assets', 'layouts', 'features', 'data']:
                shutil.copytree(DASHBOARD / name, source / name, ignore=shutil.ignore_patterns('__pycache__'))
            shutil.copytree(DASHBOARD / '.tools/icons', source / '.tools/icons')
            shutil.copyfile(DASHBOARD / 'hugo.toml', source / 'hugo.toml')
            (source / 'data/inventory.json').write_text(json.dumps(data))
            subprocess.run(['hugo', '--source', str(source), '--baseURL', self.base_url, '--minify'], check=True, capture_output=True)
            def serve(route):
                relative = urlsplit(route.request.url).path[len(urlsplit(self.base_url).path):]
                path = source / 'public' / (relative or 'index.html')
                route.fulfill(path=str(path), content_type=mimetypes.guess_type(str(path))[0] or 'application/octet-stream')
            self.page.route(self.origin + '/**', serve)
            self.page.goto(self.base_url + '?compare=changed')
            removed = self.page.locator('tr[data-package="bitwarden"]')
            expect(removed).to_be_visible()
            expect(removed).to_contain_text('削除')
            self.close_sidebar()
            removed.locator('.package-detail').click()
            expect(self.page.locator('#detail-content')).to_contain_text('現在: なし')
            self.assertIn('/blob/' + 'b' * 40 + '/', self.page.locator('#detail-content a[href*="/blob/"]').first.get_attribute('href'))
            self.page.keyboard.press('Escape')
            self.close_sidebar()
            self.page.locator('tr[data-package="git"] button[data-profile="darwin"]').first.click()
            expect(self.page.locator('#detail-content')).to_contain_text('fixture-old')
            expect(self.page.locator('#detail-content')).to_contain_text('バージョン変更')
            self.page.keyboard.press('Escape')
            self.open_sidebar()
            self.page.locator('#comparison').select_option('all', force=True)
            expect(removed).to_be_hidden()
            self.open_sidebar()
            self.page.locator('#comparison').select_option('duplicates', force=True)
            self.open_sidebar()
            self.page.locator('#search').fill('ghostty')
            expect(self.visible_rows()).to_have_count(2)
            self.open_sidebar()
            self.page.locator('#environment').select_option('linux-gui')
            expect(self.visible_rows()).to_have_count(0)
            self.open_sidebar()
            self.page.locator('#environment').select_option('darwin')
            expect(self.visible_rows()).to_have_count(2)
            self.close_sidebar()
            self.page.locator('tr[data-package="ghostty"][data-provider="homebrew"] .package-detail').click()
            expect(self.page.locator('#detail-content')).to_contain_text('異なる実体が複数')
            self.page.keyboard.press('Escape')
            self.open_sidebar()
            self.page.locator('#comparison').select_option('selected', force=True)
            expect(removed).to_be_hidden()

    def test_bulk_install_commands_copy_directly(self):
        self.context.grant_permissions(['clipboard-read', 'clipboard-write'], origin=self.origin)
        section = self.page.locator('aside [data-setup]')
        expect(section).to_be_visible()
        prefix = 'curl -fsSL https://raw.githubusercontent.com/micanis/dotfiles/main/bootstrap/install.sh | '
        for profile, suffix in [('darwin', 'sh'), ('linux-gui', 'sh -s -- linux-gui'), ('linux-headless', 'sh -s -- linux-headless')]:
            with self.subTest(profile=profile):
                row = section.locator(f'[data-setup-profile="{profile}"]')
                row.locator('[data-copy]').click()
                expect(row.locator('[role="status"]')).to_have_text('コピーしました')
                self.assertEqual(self.page.evaluate('navigator.clipboard.readText()'), prefix + suffix)
        expect(section).to_contain_text('NixOS')
        expect(section).to_contain_text('未対応')
        expect(section.locator('[data-copy]')).to_have_count(3)
        self.close_sidebar()
        self.page.locator('tr[data-package="bat"] .package-detail').first.click()
        expect(self.page.locator('#detail-content [data-copy-command]')).to_have_count(0)

    def test_mobile_bulk_install_commands(self):
        self.page.set_viewport_size({'width': 390, 'height': 844})
        self.page.locator('footer details > summary').filter(has_text='一括インストール').click()
        section = self.page.locator('footer [data-setup]')
        row = section.locator('[data-setup-profile="linux-gui"]')
        row.locator('summary').click()
        expect(row.locator('[data-copy-command]')).to_contain_text('| sh -s -- linux-gui')
        self.assertTrue(self.page.evaluate('document.documentElement.scrollWidth <= innerWidth'))
        expect(self.page.locator('#environment')).to_have_value('all')

    def test_clipboard_denied_leaves_command_selectable(self):
        self.page.evaluate("Object.defineProperty(navigator, 'clipboard', {value: {writeText: async () => {throw new Error('denied')}}})")
        row = self.page.locator('aside [data-setup-profile="darwin"]')
        row.locator('[data-copy]').click()
        expect(row.locator('[role="status"]')).to_contain_text('手動でコピー')
        expect(row.locator('[data-copy-command]')).to_be_visible()
        self.assertEqual(self.page.evaluate('getSelection().toString()'), row.locator('[data-copy-command]').text_content())

    def test_sidebar_toggle_preserves_filters_and_search_reopens(self):
        sidebar = self.page.locator('#package-sidebar')
        toggle = self.page.locator('#sidebar-toggle')
        self.page.locator('#environment').select_option('linux-gui')
        width = self.page.locator('#package-table').bounding_box()['width']
        self.assertEqual(sidebar.bounding_box()['x'], self.page.locator('#package-table').bounding_box()['x'])
        toggle.click()
        expect(sidebar).to_be_hidden()
        expect(toggle).to_have_attribute('aria-expanded', 'false')
        self.assertEqual(self.page.locator('#package-table').bounding_box()['width'], width)
        expect(self.page.locator('#environment')).to_have_value('linux-gui')
        self.page.reload()
        expect(sidebar).to_be_hidden()
        self.page.keyboard.press('/')
        expect(sidebar).to_be_visible()
        expect(self.page.locator('#search')).to_be_focused()
        expect(toggle).to_have_attribute('aria-expanded', 'true')
        expect(self.page.locator('#environment')).to_have_value('linux-gui')
        self.page.keyboard.press('Escape')
        expect(sidebar).to_be_hidden()
        expect(toggle).to_be_focused()
        self.page.set_viewport_size({'width': 390, 'height': 844})
        toggle.click()
        expect(sidebar).to_be_visible()
        toggle.click()
        expect(sidebar).to_be_hidden()
        self.assertTrue(self.page.evaluate('document.documentElement.scrollWidth <= innerWidth'))

    def test_strong_glass_and_hidden_scrollbar(self):
        backdrop = self.page.locator('#package-sidebar').evaluate('element => getComputedStyle(element).backdropFilter')
        self.assertIn('blur(20px)', backdrop)
        self.assertIn('saturate(1.8)', backdrop)
        self.assertEqual(self.page.locator('#package-table').evaluate('element => getComputedStyle(element).scrollbarWidth'), 'none')
        self.close_sidebar()
        self.page.locator('#package-table').hover()
        self.page.mouse.wheel(0, 500)
        self.page.wait_for_function("document.querySelector('#package-table').scrollTop > 0")

    def test_sidebar_navigation_and_responsive_state(self):
        navigation = self.page.get_by_role('navigation', name='表示対象')
        expect(navigation).to_be_visible()
        navigation.get_by_role('button', name='重複候補', exact=True).click()
        expect(navigation.get_by_role('button', name='重複候補', exact=True)).to_have_attribute('aria-pressed', 'true')
        self.assertEqual(self.query()['compare'], ['duplicates'])
        self.page.set_viewport_size({'width': 390, 'height': 844})
        expect(navigation).to_be_hidden()
        expect(self.page.locator('#comparison')).to_have_value('duplicates')
        self.open_sidebar()
        self.page.locator('#comparison').select_option('selected')
        self.page.set_viewport_size({'width': 1440, 'height': 1000})
        expect(navigation.get_by_role('button', name='自分で選んだもの', exact=True)).to_have_attribute('aria-pressed', 'true')
        self.page.go_back()
        expect(navigation.get_by_role('button', name='重複候補', exact=True)).to_have_attribute('aria-pressed', 'true')

    def test_selected_and_automatic_views(self):
        self.page.goto(self.base_url)
        expect(self.page.locator('#comparison')).to_have_value('selected')
        expect(self.visible_rows()).to_have_count(sum(bool(row['selectedProfiles']) for row in self.rows if not row['historical']))
        expect(self.page.locator('tr[data-package="git"]').first).to_be_visible()
        expect(self.page.locator('tr[data-package="hm-session-vars.sh"]:visible')).to_have_count(0)
        self.open_sidebar()
        self.page.locator('#comparison').select_option('automatic', force=True)
        expect(self.page.locator('tr[data-package="hm-session-vars.sh"]').first).to_be_visible()
        self.open_sidebar()
        self.page.locator('#environment').select_option('darwin')
        expect(self.visible_rows()).to_have_count(sum('darwin' in row['automaticProfiles'] for row in self.rows if not row['historical']))

    def test_changes_and_duplicates_views(self):
        self.open_sidebar()
        self.page.locator('#comparison').select_option('changed', force=True)
        expect(self.page.locator('#comparison-note')).to_be_visible()
        expect(self.visible_rows()).to_have_count(sum(bool(row['changedProfiles']) for row in self.rows))
        self.open_sidebar()
        self.page.locator('#comparison').select_option('duplicates', force=True)
        expect(self.visible_rows()).to_have_count(sum(bool(row['duplicateProfiles']) for row in self.rows if not row['historical']))
        expect(self.page.locator('tr[data-package="ghostty"]:visible')).to_have_count(0)

    def test_static_icons_and_initial_table(self):
        expect(self.page.locator("svg[data-icon]")).to_have_count(3)
        expect(self.page.locator("i[data-lucide], #lucide-icons")).to_have_count(0)
        expect(self.visible_rows()).to_have_count(len(self.rows))
        expect(self.page.locator(".environment-card")).to_have_count(0)
        expect(self.page.get_by_role("complementary", name="パッケージの絞り込み")).to_have_count(1)
        self.assertLess(self.page.locator('#package-rows tr').first.bounding_box()['y'], 200)

    def test_controls_and_details_have_no_rounded_corners(self):
        for selector in [".input", ".select", ".badge", ".kbd", ".package-detail"]:
            with self.subTest(selector=selector):
                self.assertTrue(self.page.locator(selector).first.evaluate(
                    "element => ['borderTopLeftRadius', 'borderTopRightRadius', 'borderBottomLeftRadius', 'borderBottomRightRadius'].every(key => getComputedStyle(element)[key] === '0px')"
                ))
        self.close_sidebar()
        self.page.locator('tr[data-package="ghostty"][data-provider="homebrew"] .package-detail').click()
        self.assertEqual(self.page.locator('#package-detail .modal-box').evaluate("element => getComputedStyle(element).borderRadius"), '0px')

    def test_deep_link_reload_and_reset(self):
        self.open_sidebar()
        self.page.goto(self.base_url + "?env=linux-gui&source=official-binary&q=codex&compare=common&keep=1#packages")
        for control, value in [("environment", "linux-gui"), ("provider", "official-binary"),
                               ("search", "codex"), ("comparison", "common")]:
            expect(self.page.locator(f"#{control}")).to_have_value(value)
        expect(self.visible_rows()).to_have_count(1)
        self.page.reload()
        expect(self.visible_rows()).to_have_count(1)
        expect(self.page.locator('#environment')).to_have_value("linux-gui")
        self.open_sidebar()
        self.page.locator('#environment').select_option("darwin")
        expect(self.page.locator("#empty-state")).to_be_visible()
        self.page.locator("#reset").click()
        expect(self.visible_rows()).to_have_count(sum(bool(row["selectedProfiles"]) for row in self.rows if not row["historical"]))
        self.assertEqual(self.query(), {"keep": ["1"]})
        self.assertEqual(urlsplit(self.page.url).fragment, "packages")

    def test_back_and_forward_restore_filters(self):
        self.open_sidebar()
        self.page.locator("#environment").select_option("linux-gui")
        self.open_sidebar()
        self.page.locator("#provider").select_option("nixpkgs")
        self.page.go_back()
        expect(self.page.locator("#environment")).to_have_value("linux-gui")
        expect(self.page.locator("#provider")).to_have_value("all")
        self.page.go_forward()
        expect(self.page.locator("#provider")).to_have_value("nixpkgs")
        self.assertEqual(self.query()["source"], ["nixpkgs"])

    def test_search_encoding_and_history(self):
        before = self.page.evaluate("history.length")
        self.open_sidebar()
        self.page.locator("#search").fill("a&b + 日本語")
        self.assertEqual(self.query()["q"], ["a&b + 日本語"])
        self.assertEqual(self.page.evaluate("history.length"), before)
        self.page.reload()
        expect(self.page.locator("#search")).to_have_value("a&b + 日本語")

    def test_invalid_url_values_are_normalized(self):
        self.page.goto(self.base_url + "?env=unknown&source=unknown&compare=unknown&keep=yes")
        expect(self.page.locator("#environment")).to_have_value("all")
        expect(self.visible_rows()).to_have_count(sum(bool(row["selectedProfiles"]) for row in self.rows if not row["historical"]))
        self.assertEqual(self.query(), {"keep": ["yes"]})

    def test_provider_must_match_selected_environment(self):
        self.open_sidebar()
        self.page.locator("#search").fill("codex")
        self.open_sidebar()
        self.page.locator("#environment").select_option("darwin")
        self.open_sidebar()
        self.page.locator("#provider").select_option("official-binary")
        expect(self.page.locator("#empty-state")).to_be_visible()
        self.open_sidebar()
        self.page.locator("#environment").select_option("linux-gui")
        expect(self.visible_rows()).to_have_count(1)
        self.close_sidebar()
        self.page.locator('tr[data-package="codex"][data-provider="official-binary"] button[data-profile="linux-gui"]').click()
        expect(self.page.locator("#package-detail")).to_be_visible()
        link = self.page.locator("#detail-content a").first.get_attribute("href")
        self.assertIn(f'/blob/{self.inventory["revision"]}/modules/home/linux/default.nix', link)

    def test_common_and_different_packages(self):
        self.open_sidebar()
        self.page.locator("#comparison").select_option("common", force=True)
        expect(self.page.locator('tr[data-package="git"]').first).to_be_visible()
        expect(self.page.locator('tr[data-package="ghostty"]:visible')).to_have_count(0)
        self.open_sidebar()
        self.page.locator("#comparison").select_option("different", force=True)
        expect(self.page.locator('tr[data-package="ghostty"]:visible')).to_have_count(2)
        expect(self.page.locator('tr[data-package="codex"]:visible')).to_have_count(2)

    def test_keyboard_and_dialog_focus(self):
        self.page.keyboard.press("/")
        expect(self.page.locator("#search")).to_be_focused()
        self.open_sidebar()
        self.page.locator("#search").fill("ghostty")
        button = self.page.locator('tr[data-package="ghostty"][data-provider="homebrew"] .package-detail')
        self.close_sidebar()
        button.focus()
        self.page.keyboard.press("Enter")
        expect(self.page.locator("#package-detail")).to_be_visible()
        self.page.keyboard.press("Escape")
        expect(self.page.locator("#package-detail")).to_be_hidden()
        expect(button).to_be_focused()

    def test_mobile_list_needs_no_horizontal_scroll(self):
        self.page.set_viewport_size({"width": 390, "height": 844})
        self.assertTrue(self.page.evaluate("document.documentElement.scrollWidth <= innerWidth"))
        region = self.page.get_by_role("region", name="パッケージ一覧")
        self.assertTrue(region.evaluate("element => element.scrollWidth <= element.clientWidth + 1"))
        self.assertLess(self.visible_rows().first.bounding_box()['y'], 300)
        self.assertLessEqual(self.page.locator('tr[data-package="bat"]').first.bounding_box()['height'], 100)
        self.open_sidebar()
        self.page.locator('#search').fill('ghostty')
        brew = self.page.locator('tr[data-package="ghostty"][data-provider="homebrew"]')
        expect(brew.locator('th .badge')).to_have_text('Brew Cask')
        expect(brew.get_by_role('button', name='ghostty / macOS の詳細')).to_be_visible()

    def test_sources_are_grouped_without_losing_environments(self):
        expected = {
            (package['id'], item['provider'], item['manager'], item['version'], profile)
            for package in self.inventory['packages']
            for profile, installations in package['installations'].items()
            for item in installations
        }
        actual = {
            (row['packageId'], row['provider'], row['manager'], row['version'], profile)
            for row in self.rows for profile in row['profiles']
        }
        self.assertEqual(actual, expected)
        self.assertEqual(len({row['key'] for row in self.rows}), len(self.rows))
        headers = self.page.locator('thead [data-sort-label]').all_text_contents()
        self.assertEqual([header.strip() for header in headers], ['パッケージ', '導入元', 'バージョン', '容量目安', '対象環境'])
        brew = self.page.locator('tr[data-package="ghostty"][data-provider="homebrew"]')
        nix = self.page.locator('tr[data-package="ghostty"][data-provider="nixpkgs"]')
        expect(brew.locator('button[data-profile]')).to_have_count(1)
        expect(brew.locator('button[data-profile="darwin"]')).to_have_text('macOS')
        expect(nix.locator('button[data-profile]')).to_have_count(1)
        expect(nix.locator('button[data-profile="linux-gui"]')).to_have_text('Linux GUI')
        codex = self.page.locator('tr[data-package="codex"][data-provider="official-binary"]')
        expect(codex.locator('button[data-profile]')).to_have_count(3)

    def test_route_details_do_not_mix_providers(self):
        self.open_sidebar()
        self.page.locator('#search').fill('ghostty')
        brew = self.page.locator('tr[data-package="ghostty"][data-provider="homebrew"]')
        self.close_sidebar()
        brew.locator('.package-detail').click()
        expect(self.page.locator('#detail-profile')).to_contain_text('Brew Cask')
        expect(self.page.locator('#detail-content h3')).to_have_count(1)
        expect(self.page.locator('#detail-content h3')).to_contain_text('macOS')
        self.page.keyboard.press('Escape')
        self.close_sidebar()
        self.page.locator('tr[data-package="ghostty"][data-provider="nixpkgs"] .package-detail').click()
        expect(self.page.locator('#detail-profile')).to_contain_text('nixpkgs')
        expect(self.page.locator('#detail-content h3')).to_have_count(1)
        expect(self.page.locator('#detail-content h3')).to_contain_text('Linux GUI')

    def test_route_details_preserve_all_scopes(self):
        row = self.page.locator('tr[data-package="bash-interactive"][data-provider="nixpkgs"]').first
        self.close_sidebar()
        row.locator('button[data-profile="darwin"]').click()
        expect(self.page.locator('#detail-content h3')).to_have_count(2)
        expect(self.page.locator('#detail-content')).to_contain_text('ユーザー環境')
        expect(self.page.locator('#detail-content')).to_contain_text('システム環境')

    def test_no_javascript_still_has_table_and_icons(self):
        context = self.browser.new_context(java_script_enabled=False)
        try:
            page = context.new_page()
            page.goto(self.base_url)
            expect(page.locator("#package-rows tr")).to_have_count(len(self.rows))
            expect(page.locator("svg[data-icon]")).to_have_count(3)
            expect(page.locator("noscript")).to_be_visible()
        finally:
            context.close()

    def assert_sorted(self, key, direction):
        self.assertTrue(self.page.evaluate('''({ key, direction }) => {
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
        }''', {"key": key, "direction": direction}))

    def test_each_header_toggles_ascending_and_descending(self):
        for key in ['name', 'provider', 'version', 'size', 'environment']:
            with self.subTest(key=key):
                button = self.page.locator(f'thead button[data-sort="{key}"]')
                first = 'desc' if key == 'name' else 'asc'
                for direction in [first, 'asc' if first == 'desc' else 'desc']:
                    self.close_sidebar()
                    button.click()
                    header = self.page.locator(f'thead th:has(button[data-sort="{key}"])')
                    expect(header).to_have_attribute('aria-sort', 'ascending' if direction == 'asc' else 'descending')
                    expect(self.page.locator('thead th[aria-sort="none"]')).to_have_count(4)
                    self.assert_sorted(key, direction)
                    expect(self.visible_rows()).to_have_count(len(self.rows))

    def test_sort_url_reload_and_history_preserve_filters(self):
        self.page.goto(self.base_url + '?q=codex&env=linux-gui&source=official-binary&keep=1#packages')
        self.page.locator('thead button[data-sort="version"]').click()
        self.page.locator('thead button[data-sort="version"]').click()
        self.assertEqual(self.query()['sort'], ['version'])
        self.assertEqual(self.query()['order'], ['desc'])
        self.assertEqual(self.query()['keep'], ['1'])
        self.assertEqual(urlsplit(self.page.url).fragment, 'packages')
        self.page.reload()
        expect(self.page.locator('thead th:has(button[data-sort="version"])')).to_have_attribute('aria-sort', 'descending')
        expect(self.page.locator('#search')).to_have_value('codex')
        expect(self.page.locator('#provider')).to_have_value('official-binary')
        expect(self.page.locator('#environment')).to_have_value('linux-gui')
        expect(self.visible_rows()).to_have_count(1)
        self.page.go_back()
        expect(self.page.locator('thead th:has(button[data-sort="version"])')).to_have_attribute('aria-sort', 'ascending')
        self.page.go_forward()
        expect(self.page.locator('thead th:has(button[data-sort="version"])')).to_have_attribute('aria-sort', 'descending')

    def test_invalid_sort_url_is_normalized(self):
        self.page.goto(self.base_url + '?sort=unknown&order=unknown&keep=yes')
        self.assertEqual(self.query(), {'keep': ['yes']})
        expect(self.page.locator('thead th:has(button[data-sort="name"])')).to_have_attribute('aria-sort', 'ascending')

    def test_sort_controls_work_on_mobile(self):
        self.page.set_viewport_size({"width": 390, "height": 844})
        self.open_sidebar()
        self.page.locator('#sort-key').select_option('provider')
        self.assert_sorted('provider', 'asc')
        self.open_sidebar()
        self.page.locator('#sort-direction').click()
        self.assert_sorted('provider', 'desc')
        self.assertTrue(self.page.evaluate('document.documentElement.scrollWidth <= innerWidth'))
        self.page.set_viewport_size({"width": 1440, "height": 1000})
        expect(self.page.locator('thead th:has(button[data-sort="provider"])')).to_have_attribute('aria-sort', 'descending')

    def test_header_sort_works_with_keyboard(self):
        button = self.page.locator('thead button[data-sort="name"]')
        self.close_sidebar()
        button.focus()
        self.page.keyboard.press('Enter')
        self.assert_sorted('name', 'desc')
        self.page.keyboard.press('Space')
        self.assert_sorted('name', 'asc')

    def test_size_summary_matches_environment_metadata(self):
        packages = {package['id']: package for package in self.inventory['packages']}
        for row in self.rows:
            entries = [item for profile in row['profiles']
                       for item in packages[row['packageId']]['installations'][profile]
                       if (item['provider'], item['manager'], item['version']) ==
                          (row['provider'], row['manager'], row['version'])]
            values = [item['size']['closureBytes'] for item in entries if item['size']['status'] == 'available']
            with self.subTest(package=row['name'], provider=row['provider']):
                self.assertEqual(row['size']['known'], len(values))
                self.assertEqual(row['size']['total'], len(entries))
                if values:
                    self.assertEqual(row['size']['minBytes'], min(values))
                    self.assertEqual(row['size']['maxBytes'], max(values))
        rendered = self.page.locator('#package-rows tr').evaluate_all(
            "rows => Object.fromEntries(rows.map(row => [row.dataset.row, row.dataset.size]))")
        expected = {row['key']: str(int(row['size']['maxBytes'])) if row['size']['known'] else '' for row in self.rows}
        self.assertEqual(rendered, expected)

    def test_unmeasured_source_does_not_show_zero_size(self):
        row = self.page.locator('tr[data-package="bitwarden"][data-provider="homebrew"]')
        expect(row.locator('td').nth(2)).to_have_text('未取得')
        expect(row).to_have_attribute('data-size', '')
        self.close_sidebar()
        row.locator('.package-detail').click()
        expect(self.page.locator('#detail-content')).to_contain_text('この導入元は容量計測に未対応です')

    def test_size_sort_deep_link_and_environment_detail(self):
        self.page.goto(self.base_url + '?sort=size&order=desc')
        self.assert_sorted('size', 'desc')
        expect(self.page.locator('thead th:has(button[data-sort="size"])')).to_have_attribute('aria-sort', 'descending')
        self.open_sidebar()
        self.page.locator('#search').fill('bat')
        row = self.page.locator('tr[data-package="bat"]').first
        self.close_sidebar()
        row.locator('button[data-profile="darwin"]').click()
        expect(self.page.locator('#detail-content')).to_contain_text('依存込み目安')
        data = next(package for package in self.inventory['packages'] if package['id'] == 'bat')['installations']['darwin'][0]['size']
        if data['status'] == 'available':
            expect(self.page.locator('#detail-content')).to_contain_text('主出力')
            expect(self.page.locator('#detail-content')).to_contain_text('容量の取得元')


if __name__ == "__main__":
    unittest.main(verbosity=2)

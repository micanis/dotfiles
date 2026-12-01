.PHONY: setup inventory css build dev clean check check-data test-data browser-install test-browser

TEST_PYTHON = uv run --isolated --no-project --managed-python --python 3.13
PLAYWRIGHT = $(TEST_PYTHON) --with-requirements tests/requirements.txt python

setup:
	sh scripts/setup-tools.sh

inventory:
	sh features/inventory/export.sh

css: setup
	.tools/tailwindcss -i assets/main.css -o assets/generated/styles.css --minify

build: inventory css
	hugo --minify

dev: inventory css
	sh scripts/dev.sh

check: check-data test-data

check-data:
	sh features/inventory/validate.sh

test-data:
	$(TEST_PYTHON) python -m unittest discover -s tests -p 'test_*.py' -v

browser-install:
	$(PLAYWRIGHT) -m playwright install $(BROWSER_INSTALL_FLAGS) chromium

test-browser:
	$(PLAYWRIGHT) tests/browser.py

clean:
	rm -rf public resources assets/generated
	rm -f data/inventory.json .hugo_build.lock

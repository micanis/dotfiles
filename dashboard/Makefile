.PHONY: setup inventory css build dev clean check check-data test-data browser-install test-browser

PLAYWRIGHT = go run github.com/mxschmitt/playwright-go/cmd/playwright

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
	go test -count=1 ./features/...

browser-install:
	$(PLAYWRIGHT) install $(BROWSER_INSTALL_FLAGS) chromium

test-browser:
	go test -count=1 -tags browser -v ./tests/browser

clean:
	rm -rf public resources assets/generated
	rm -f data/inventory.json .hugo_build.lock

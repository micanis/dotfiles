#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"

css_pid=''
hugo_pid=''
cleanup() {
  # These are the two children started by this script; leave other servers alone.
  if [ -n "$css_pid" ]; then kill "$css_pid" 2>/dev/null || :; fi
  if [ -n "$hugo_pid" ]; then kill "$hugo_pid" 2>/dev/null || :; fi
  wait 2>/dev/null || :
}
trap cleanup 0
trap 'exit 130' INT
trap 'exit 143' TERM

# "always" keeps the watcher alive when the parent runs without a TTY.
.tools/tailwindcss -i assets/main.css -o assets/generated/styles.css --watch=always &
css_pid=$!
hugo server --bind 127.0.0.1 --disableFastRender "$@" &
hugo_pid=$!

# Exit if either child stops, so a dead CSS watcher cannot go unnoticed.
while kill -0 "$hugo_pid" 2>/dev/null && kill -0 "$css_pid" 2>/dev/null; do
  sleep 1
done
if ! kill -0 "$hugo_pid" 2>/dev/null; then wait "$hugo_pid"; else wait "$css_pid"; fi

#!/usr/bin/env bash
# Integration test: drive a vendored Ladybird release with rodney and prove
# the core contract works end to end: navigate, dump the DOM, evaluate JS,
# capture a PNG screenshot, and save a PDF — all through Ladybird's WebDriver
# server (the same driver Ladybird's own WPT harness uses).
#
# Requires:
#   - a built rodney binary (RODNEY_BIN or ./rodney)
#   - a vendored Ladybird release: RODNEY_LADYBIRD_HOME (extracted release
#     archive, containing bin/ladybird-driver) or RODNEY_LADYBIRD_BIN
#   - nginx (installed on demand) for the localhost proof-of-life page
# The remote target defaults to https://example.com (IANA-reserved, stable,
# robot-friendly).
#
# Usage: scripts/integration-ladybird.sh [output-dir]
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
rodney="${RODNEY_BIN:-$root/rodney}"
if [ ! -x "$rodney" ]; then
    echo "rodney binary not found at $rodney (build with: go build -o rodney .)" >&2
    exit 1
fi

out="${1:-$(mktemp -d /tmp/rodney-it.XXXXXX)}"
mkdir -p "$out"
target="${RODNEY_IT_TARGET_URL:-https://example.com}"

echo "==> Rodney: $rodney"
echo "==> Target: $target"
echo "==> Output: $out"

if [ -n "${RODNEY_LADYBIRD_HOME:-}" ]; then
    echo "==> Ladybird: $RODNEY_LADYBIRD_HOME/bin/ladybird-driver"
    ls -la "$RODNEY_LADYBIRD_HOME/bin" | head -20
fi

cleanup() {
    rc=$?
    if [ "$rc" -ne 0 ]; then
        echo "==> ladybird-driver log (tail):" >&2
        tail -60 "${RODNEY_HOME:-$HOME/.rodney}/ladybird-driver.log" 2>/dev/null || true
    fi
    "$rodney" stop >/dev/null 2>&1 || true
    [ -n "${nginx_pid:-}" ] && kill "$nginx_pid" 2>/dev/null || true
}
trap cleanup EXIT

export RODNEY_BROWSER=ladybird

"$rodney" start
"$rodney" open "$target"

dom=$("$rodney" html)
echo "$dom" | grep -qi "<title" || { echo "FAIL: DOM dump has no <title>" >&2; exit 1; }
echo "$dom" > "$out/dom.html"

"$rodney" assert "document.title.length > 0" >/dev/null

echo "==> Diagnostics: direct WebDriver element-lookup probes"
state_file="${RODNEY_HOME:-$HOME/.rodney}/state.json"
driver_url=$(python3 -c "import json;print(json.load(open('$state_file'))['driver_url'])")
sid=$(python3 -c "import json;print(json.load(open('$state_file'))['session_id'])")
for probe in '{"using":"css selector","value":"h1"}' '{"using":"css selector","value":"body"}' '{"using":"tag name","value":"h1"}' '{"using":"css selector","value":"*"}'; do
    echo "PROBE $probe"
    curl -s --max-time 20 -X POST "$driver_url/session/$sid/element" -H 'Content-Type: application/json' -d "$probe" | head -c 300
    echo
done
echo "PROBE source (first 600 chars)"
curl -s --max-time 20 "$driver_url/session/$sid/source" | head -c 600
echo

"$rodney" screenshot "$out/page.png"
magic=$(head -c 8 "$out/page.png" | od -An -tx1 | tr -d ' \n')
[ "$magic" = "89504e470d0a1a0a" ] || { echo "FAIL: screenshot is not a PNG ($magic)" >&2; exit 1; }

"$rodney" screenshot-el "h1" "$out/element.png"
magic=$(head -c 8 "$out/element.png" | od -An -tx1 | tr -d ' \n')
[ "$magic" = "89504e470d0a1a0a" ] || { echo "FAIL: element screenshot is not a PNG ($magic)" >&2; exit 1; }

"$rodney" pdf "$out/page.pdf"
head -c 5 "$out/page.pdf" | grep -q "%PDF-" || { echo "FAIL: pdf is not a PDF" >&2; exit 1; }

echo "==> Kata against $target passed"

# --- Proof of life: injected JS on an nginx localhost site ---
# Serves a fixture page on loopback, navigates the same WebDriver session to
# it, injects JS through the driver (the way Ladybird's own WPT harness runs
# test scripts) that mutates the page and pings the server, then proves the
# injection ran two ways: reading the mutated DOM back, and grepping nginx's
# access log for the ping.
if ! command -v nginx >/dev/null 2>&1; then
    apt-get update -qq && apt-get install -y -qq nginx \
        || { echo "SKIP: proof of life needs nginx and it could not be installed" >&2
             [ "${RODNEY_IT_REQUIRE_PROOF:-0}" = "1" ] && exit 1 || true; }
fi

if command -v nginx >/dev/null 2>&1; then
    nginx_dist="/tmp/rodney-it-nginx"
    rm -rf "$nginx_dist"
    mkdir -p "$nginx_dist/www" "$nginx_dist/logs"
    cat > "$nginx_dist/www/index.html" <<'HTML'
<!doctype html>
<title>nginx proof of life</title>
<h1 id="proof">waiting</h1>
HTML
    cat > "$nginx_dist/nginx.conf" <<CONF
daemon off;
error_log $nginx_dist/logs/error.log;
pid $nginx_dist/nginx.pid;
events { worker_connections 16; }
http {
    access_log $nginx_dist/logs/access.log;
    server { listen 127.0.0.1:8080; root $nginx_dist/www; }
}
CONF

    nginx -c "$nginx_dist/nginx.conf" &
    nginx_pid=$!

    "$rodney" open "http://127.0.0.1:8080/"

    injected=$("$rodney" js "document.getElementById('proof').textContent = 'ALIVE'; fetch('/proof-of-life?channel=webdriver'); 'injected'")
    [ "$injected" = "injected" ] || { echo "FAIL: injected JS returned '$injected'" >&2; exit 1; }

    readback=$("$rodney" js "document.getElementById('proof').textContent")
    [ "$readback" = "ALIVE" ] || { echo "FAIL: injected JS did not mutate the page (read back '$readback')" >&2; exit 1; }

    "$rodney" html | grep -q "ALIVE" || { echo "FAIL: DOM dump does not show the mutation" >&2; exit 1; }

    grep -q "proof-of-life" "$nginx_dist/logs/access.log" \
        || { echo "FAIL: nginx access log has no proof-of-life hit" >&2; cat "$nginx_dist/logs/access.log" >&2; exit 1; }
    cp "$nginx_dist/logs/access.log" "$out/nginx-access.log"

    echo "==> Proof of life passed (DOM readback + nginx access log hit)"
else
    echo "==> Proof of life skipped (no nginx)"
fi

"$rodney" stop

echo "==> Integration test passed: $out"
ls -la "$out"

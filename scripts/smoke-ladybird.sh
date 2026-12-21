#!/usr/bin/env bash
# Smoke test the Ladybird WebDriver server (bin/ladybird-driver) built by
# scripts/build-ladybird.sh: create a headless session, navigate to a locally
# served page, evaluate JavaScript, and capture a screenshot.
#
# Usage: scripts/smoke-ladybird.sh [output-dir]
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
preset="${LADYBIRD_PRESET:-Release}"
build="$root/ladybird/Build/$(echo "$preset" | tr 'A-Z' 'a-z')"
out="${1:-$(mktemp -d /tmp/ladybird-smoke.XXXXXX)}"
mkdir -p "$out"

driver=""
for candidate in "$build/bin/ladybird-driver" "$build/bin/Ladybird.app/Contents/MacOS/ladybird-driver"; do
    if [ -x "$candidate" ]; then
        driver="$candidate"
        break
    fi
done
if [ -z "$driver" ]; then
    echo "error: ladybird-driver not found under $build (run scripts/build-ladybird.sh first)" >&2
    exit 1
fi

echo "==> Driver: $driver"
echo "==> Output: $out"

# The harness below mirrors Documentation/WebDriver.md in the Ladybird submodule:
# it serves a page and script from a resource map, drives a headless session over
# the WebDriver HTTP API, and checks that script evaluation and screenshots work.
python3 - "$driver" "$out" <<'PY'
import base64
import http.client
import json
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path

driver, out = Path(sys.argv[1]), Path(sys.argv[2])

with socket.socket() as listener:
    listener.bind(("127.0.0.1", 0))
    port = listener.getsockname()[1]

def request(method, path, body=None):
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
    try:
        connection.request(
            method, path,
            body=json.dumps(body) if body is not None else None,
            headers={"Content-Type": "application/json"},
        )
        response = connection.getresponse()
        payload = json.loads(response.read())
        if response.status != 200:
            raise RuntimeError(f"{method} {path}: {response.status}: {payload}")
        return payload["value"]
    finally:
        connection.close()

with tempfile.TemporaryDirectory(prefix="ladybird-smoke-") as temporary:
    root = Path(temporary)
    page = root / "index.html"
    page.write_text(
        "<!doctype html><title>Rodney smoke</title>"
        "<h1 id='result'>Waiting for script</h1>"
        "<script src='/probe.js'></script>",
        encoding="utf-8",
    )
    script = root / "probe.js"
    script.write_text(
        "document.getElementById('result').textContent = 'Local override loaded';",
        encoding="utf-8",
    )
    resource_map = root / "resources.json"
    resource_map.write_text(json.dumps({"substitutions": [
        {"url": "https://rodney.example/", "file": str(page), "content_type": "text/html"},
        {"url": "https://rodney.example/probe.js", "file": str(script), "content_type": "text/javascript"},
    ]}))

    with (out / "driver.log").open("w") as log:
        process = subprocess.Popen([
            str(driver), "--headless", "--listen-address", "127.0.0.1",
            "--port", str(port), "--resource-map", str(resource_map),
        ], stdout=log, stderr=subprocess.STDOUT)
        session = None
        try:
            deadline = time.monotonic() + 60
            while True:
                if process.poll() is not None:
                    raise RuntimeError("WebDriver exited; see driver.log")
                try:
                    with socket.create_connection(("127.0.0.1", port), timeout=0.1):
                        break
                except OSError:
                    if time.monotonic() >= deadline:
                        raise RuntimeError("WebDriver did not start; see driver.log") from None
                    time.sleep(0.05)

            session = request("POST", "/session", {
                "capabilities": {"alwaysMatch": {"ladybird:headless": True}}
            })["sessionId"]
            endpoint = f"/session/{session}"
            request("POST", endpoint + "/timeouts", {"pageLoad": 30000, "script": 30000})
            request("POST", endpoint + "/url", {"url": "https://rodney.example/"})
            result = request("POST", endpoint + "/execute/sync", {
                "script": "return {url: location.href, text: document.getElementById('result').textContent};",
                "args": [],
            })
            assert result["text"] == "Local override loaded", result

            title = request("GET", endpoint + "/title")
            assert title == "Rodney smoke", title

            cookies = request("GET", endpoint + "/cookie")
            assert isinstance(cookies, list), cookies

            screenshot = request("GET", endpoint + "/screenshot")
            png = base64.b64decode(screenshot, validate=True)
            assert png[:8] == b"\x89PNG\r\n\x1a\n", "screenshot is not a PNG"
            (out / "smoke.png").write_bytes(png)

            pdf = request("POST", endpoint + "/print", {})
            decoded = base64.b64decode(pdf, validate=True)
            assert decoded[:5] == b"%PDF-", "print output is not a PDF"
            (out / "smoke.pdf").write_bytes(decoded)
        finally:
            if session is not None:
                try:
                    request("DELETE", f"/session/{session}")
                except Exception:
                    pass
            process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
PY

echo "==> Smoke test passed"

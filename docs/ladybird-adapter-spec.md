# Rodney ↔ Ladybird adapter: feasibility and design specification

Status: **proposal — not implemented**. Verified against Ladybird release tag
[`2026.51.2`](https://github.com/LadybirdBrowser/ladybird/releases/tag/2026.51.2)
(pinned in the `ladybird/` submodule on this branch).

## TL;DR

Ladybird ships a standards-grade automation surface: a W3C **WebDriver**
HTTP service (`bin/ladybird-driver`, `Services/WebDriver/`) with headless
sessions, navigation, script execution, element interaction, cookies,
screenshots and print-to-PDF. It covers essentially everything Rodney's CLI
contract needs. **Recommendation: a thin Go-side adapter** (a WebDriver
backend behind Rodney's existing command surface) with **minimal changes to
Rodney itself** and **zero changes to Ladybird**. A custom rebuild of Rodney is
not required, but a small internal backend interface is the right structural
investment so it remains possible.

## 1. What Rodney requires of the browser today

Rodney drives Chrome through the Chrome DevTools Protocol (CDP) via
[go-rod](https://github.com/go-rod/rod). The obligations it places on the
browser are:

| Affordance | How Rodney uses it today |
| --- | --- |
| Launch + persistent process | `rodney start` launches headless Chrome and persists its WebSocket debug URL and PID in `~/.rodney/state.json`; each CLI invocation is short-lived and reconnects (`main.go`: `cmdStart`, `connectBrowser`) |
| Attach to an existing browser | `rodney connect host:port` probes `/json/version` for the CDP WebSocket URL |
| Tab management | `Target.getTargets`-style listing, switching, opening, closing (`pages`, `page`, `newpage`, `closepage`) |
| Navigation | navigate, back, forward, reload (+bypass cache), wait for load/stable/idle |
| JS evaluation in page context | `Runtime.evaluate` with serialized return values (`js`, `assert`, `select`, `submit`, `download`) |
| DOM queries | CSS-selector element lookup: existence, count, visibility, text, attribute, outer HTML |
| Input | click, type, clear, set files on `<input type=file>`, hover, focus |
| Cookies | `Network.*`: get/set/delete, filtered by name/domain/path |
| Capture | viewport/full-page and per-element screenshots (`Page.captureScreenshot`), print to PDF (`Page.printToPDF`) |
| Accessibility | `Accessibility.getFullAXTree` / `queryAXTree` (`ax-*` commands) |
| Cache | `Network.clearBrowserCache` |

## 2. What Ladybird provides (verified at 2026.51.2)

Ladybird does **not** implement CDP. It has three automation-relevant surfaces:

1. **WebDriver service** — `Services/WebDriver/`, built as `bin/ladybird-driver`.
   A standalone HTTP server implementing the W3C WebDriver standard. It
   launches and manages the browser and its helper processes itself, supports
   `--headless`, `--profile-path`, and a `--resource-map` that substitutes local
   files for HTTP resources (useful for deterministic tests). Verified endpoint
   surface (from `Services/WebDriver/Client.cpp`): session create/delete,
   timeouts, get/navigate URL, back, forward, refresh, title, window
   handles/switch/new/close, window rect/maximize, element location strategies,
   element text/attribute/property/css/rect/enabled/selected, click/clear/send
   keys, get source, `execute/sync` + `execute/async` script evaluation, cookie
   get/set/delete (all cookies and by name), user actions (hover, pointer
   events), alerts, viewport and **element screenshots**, **print-to-PDF**
   (`POST /session/{id}/print`, returns base64 PDF), plus
   `element/{id}/computedrole` and `computedlabel`.
2. **Firefox-style DevTools server** — `Libraries/LibDevTools/`, enabled with
   `--devtools[=port]`. DOM inspection, computed style, box model, highlighters,
   and a console actor that evaluates JS (grip serialization). Aimed at an
   interactive Firefox DevTools client; several listeners are stubs. It is
   **not** Ladybird's automation path: their own web-platform-test harness
   (`Meta/WPT.sh`) runs wptrunner against Ladybird through the WebDriver
   service (`WEBDRIVER_BINARY=.../ladybird-driver`), and the WebDriver-launched
   browser does not host a DevTools server (the driver does not forward
   `--devtools`). Ladybird's WebDriver server is therefore the native,
   CI-hardened automation surface, and the right substrate for Rodney.
3. **Test harnesses** — `test-web` (LibWeb text/layout/ref/screenshot regression
   tests with expected-output snapshots), `test-js` (JS engine conformance),
   `TestLibWebView` headless integration tests, and WPT import infrastructure
   (`Meta/WPT.sh`). These are Ladybird's own regression tooling, not a
   programmatic API; they are useful references but not the right substrate for
   Rodney's CLI contract.

## 3. Command-by-command gap analysis

Legend: ✅ direct WebDriver mapping · 🔶 adapter work or partial · ❌ no
affordance today.

| Rodney command | Ladybird WebDriver mapping | Verdict |
| --- | --- | --- |
| `start` | Launch `ladybird-driver`, `POST /session` with `ladybird:headless` | ✅ (adapter owns the process, see §5) |
| `connect host:port` | Point at an already-running `ladybird-driver`'s HTTP port | 🔶 same shape as `start`, minus process ownership |
| `stop` | `DELETE /session/{id}` then terminate driver by PID | ✅ |
| `status` | `GET /status`, `GET /url`, `GET /title` | ✅ |
| `open URL` | `POST /url` (waits per page-load strategy) | ✅ |
| `back` / `forward` / `reload` | `POST /back` / `/forward` / `/refresh` | ✅ (`--hard` cache bypass: ❌ minor) |
| `url` / `title` | `GET /url` / `GET /title` | ✅ |
| `html [selector]` | `GET /source` (page) or `POST /element` + JS `outerHTML` | ✅ |
| `text` / `attr` / `exists` / `count` / `visible` | `POST /element(s)`, `GET /element/{id}/text` / `/attribute/{name}` / `/selected` | ✅ |
| `js EXPR` | `POST /execute/sync` (W3C script evaluation, args + async variant) | ✅ |
| `assert EXPR [expected]` | same as `js` | ✅ |
| `click` / `input` / `clear` / `hover` / `focus` | `POST /element/{id}/click` / `/value` / `/clear`, `POST /actions`, JS focus | ✅ |
| `file` (set file input) | send-keys on file inputs; upstream support **needs verification** | 🔶 |
| `select` / `submit` | JS via `execute/sync` (exactly what Rodney does today) | ✅ |
| `download` | in-page `fetch()` via `execute/sync` (same as today) | ✅ |
| `cookie set/get/list/delete` | `GET/POST/DELETE /cookie[/{name}]` | ✅ |
| `screenshot` | `GET /screenshot` (viewport), window rect for sizing | ✅ (full-page: 🔶 verify; BiDi capture supports it, classic endpoint is viewport-scoped) |
| `screenshot-el` | `GET /element/{id}/screenshot` | ✅ |
| `pdf out.pdf` | `POST /print` → base64 PDF | 🔶 endpoint present, but WebContent's implementation is a FIXME stub as of 2026.51.2 ("Print not implemented"); re-check per release |
| `wait` / `waitload` | implicit wait + page-load strategy | ✅ |
| `waitstable` / `waitidle` | poll via `execute/sync` | 🔶 emulated |
| `pages` / `page` / `newpage` / `closepage` | `GET /window/handles`, `POST /window`, `POST /window/new`, `DELETE /window` | ✅ |
| `clear-cache` | none | ❌ (mostly moot: driver uses a temp profile per session) |
| `ax-tree` / `ax-find` / `ax-node` | `computedrole` / `computedlabel` per element; no full-AX-tree dump | 🔶 subset; full tree ❌ |
| `--insecure` (ignore TLS errors) | no equivalent capability found | 🔶 verify / possible gap |

Coverage: the core contract — navigate, evaluate JS, screenshot, PDF, cookies,
tabs, element interaction — is fully served. The gaps are peripheral
(`ax-tree` full dump, cache clearing, hard reload, TLS-ignore, file-upload
verification).

## 4. Options considered

**Option A — Go-side adapter behind Rodney's CLI (recommended).** Keep
Rodney's CLI byte-for-byte compatible. Introduce a small internal backend
interface (the seam go-rod already occupies) and add a WebDriver backend that
translates Rodney's operations to WebDriver HTTP calls against
`ladybird-driver`. Estimated 1–2k lines of Go; no new dependencies (`net/http`
suffices); no Ladybird changes. Gaps from §3 surface as clear
"not supported by Ladybird" errors initially.

**Option B — implement CDP inside Ladybird (upstream).** Would let unmodified
Rodney talk to Ladybird, but CDP is Chrome-specific, huge, and upstream has
deliberately chosen WebDriver + Firefox DevTools protocols. Months of effort,
high churn, contradicts upstream direction. Not recommended.

**Option C — custom rebuild of Rodney around Ladybird.** A `rodney-ladybird`
binary sharing only concept with Rodney. Unnecessary given Option A's coverage;
only justified if the persistent-process model (§5) proves untenable. Keeping
Option A's backend interface small makes pivoting to C cheap.

## 5. Recommended architecture (Option A)

Rodney's architecture is "one long-lived browser, many short-lived CLI
invocations". Ladybird's WebDriver server fits it almost 1:1:

```
rodney start
  → spawn ladybird-driver --headless --listen-address 127.0.0.1 --port 0
  → POST /session {ladybird:headless: true}
  → persist {driver_pid, port, session_id} in ~/.rodney/state.json
  → driver keeps running after the CLI exits (same as Chrome today)

rodney <cmd>
  → load state.json → HTTP call(s) to 127.0.0.1:<port> → print result → exit

rodney stop
  → DELETE /session/{id} → SIGTERM driver PID (only if we launched it)
```

Notes:
- Tabs map to WebDriver top-level browsing contexts (windows), so `pages`,
  `page`, `newpage`, `closepage` keep their semantics and the
  `active_page` index in `state.json` becomes a window handle.
- The `connect` command re-points Rodney at an externally launched
  `ladybird-driver` (PID 0 in state, never killed by `stop`), mirroring
  today's remote-Chrome behaviour.
- Implementation shape: extract the ~15 operations in `withPage()`-style
  helpers (navigate, eval, query, click, cookies, capture…) behind an
  interface; `chromeBackend` wraps the existing go-rod code unchanged;
  `ladybirdBackend` implements it over `net/http` + WebDriver. `rodney start
  --browser ladybird` (or `RODNEY_BROWSER=ladybird`) selects it.

## 6. Risks and mitigations

- **Alpha churn.** Ladybird tags weekly alphas; automation endpoints carry
  `ladybird:` extensions. Mitigation: pin the submodule to release tags
  (as done here); re-pin and re-run the smoke test per bump.
- **First CI run duration.** A cold Release build (vcpkg dependencies +
  engine) can take 1–2 h on a 4-core runner. Mitigation: the CI job caches
  ccache and the vcpkg binary cache; later runs are incremental. If it stays
  too slow, scope the CI build to `LADYBIRD_TARGETS=WebDriver` (still builds
  the whole engine), keeping full builds local.
- **Unverified details.** File-input support, full-page screenshots, and
  TLS-error tolerance need a hands-on pass; each has a documented fallback in
  §3.
- **Headless rendering in CI.** Proven feasible — Ladybird's own CI runs its
  LibWeb headless test suites in the same container image this branch's CI
  job uses.

## 7. Proposed milestones (not actioned in this branch)

1. This branch: submodule + build script + CI build + smoke test (done here).
2. Backend interface extraction in Rodney; `ladybirdBackend` for the core
   loop (`start/stop/open/url/title/js/screenshot`), wired behind
   `--browser ladybird`.
3. Element interaction + cookies + tabs parity.
4. PDF via `/print`; document remaining gaps as explicit CLI errors.
5. Decide on `ax-*` (subset via `computedrole` vs. upstream contribution).

## 8. Vendored releases

Rodney binds to a **vendored Ladybird release** rather than building the
submodule on every CI run:

- The on-demand **Vendor Ladybird** workflow
  (`.github/workflows/vendor-ladybird.yml`, `workflow_dispatch` with a
  `ladybird_tag` input) builds the given upstream tag unmodified, installs the
  `ladybird_Runtime` component (same packaging Ladybird's own AppImage job
  uses), and publishes it as a `ladybird-<tag>` release on this repository.
- `LADYBIRD_RELEASE` names the tag Rodney is bound to (kept in sync with the
  submodule pointer). Adopting a new vendored release = run the vendor
  workflow for the tag, then bump both.
- CI and the release pipeline build Rodney, download the vendored release,
  and integration-test it with `scripts/integration-ladybird.sh`: navigate to
  a robot-friendly target (default `https://example.com`), dump the DOM,
  evaluate JS, capture viewport + element screenshots, and save a PDF.

## 9. Addendum (post-POC): hybrid automation channels

POC status: **working end-to-end**. `ladybird-2026.51.2` is vendored and
published on this repository; CI builds Rodney against it and runs the
integration kata green (DOM dump, JS assert, screenshots; print-to-PDF is
XFAIL — endpoint present, WebContent FIXME stub in 2026.51.2).

Channel strategy going forward — route per affordance, not per browser:

- **Default to the WebDriver service** for anything touching churn-prone
  internals (JS evaluation/injection, navigation, input, cookies). It is what
  Ladybird's own test harness must keep working as they optimize the engine,
  so it is the stable contract.
- **W3C-DevTools-style read-only affordances** (DOM dumps, box model, computed
  style) are cheap for upstream to expose and stable to consume; if a given
  read-only need is not met by WebDriver, a direct LibDevTools shim may fill
  it. But the driver does not forward `--devtools`, so this means a
  separately-launched browser or an upstream ask — revisit only when a real
  gap appears.
- **The shim owns the routing.** Rodney's CLI stays fixed; the backend decides
  per-command which channel to use. As Ladybird approaches stability (1.0),
  migrate individual commands toward whichever standard interface covers them;
  the shim absorbs the change.

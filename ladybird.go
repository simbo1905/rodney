package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// W3C WebDriver element identifier key used in element references.
const w3cElementKey = "element-6066-11e4-a52e-4f735466cecf"

// wdClient is a minimal WebDriver HTTP client bound to one session.
type wdClient struct {
	base    string
	session string
}

func (c *wdClient) do(method, path string, body any) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach Ladybird WebDriver at %s (is it still running?): %w", c.base, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("unexpected WebDriver response from %s %s", method, path)
	}
	var wdErr struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(envelope.Value, &wdErr) == nil && wdErr.Error != "" {
		return nil, fmt.Errorf("webdriver %s: %s", wdErr.Error, wdErr.Message)
	}
	return envelope.Value, nil
}

func (c *wdClient) sessionPath(suffix string) string {
	return "/session/" + c.session + suffix
}

func (c *wdClient) get(suffix string) (json.RawMessage, error) {
	return c.do(http.MethodGet, c.sessionPath(suffix), nil)
}

func (c *wdClient) post(suffix string, body any) (json.RawMessage, error) {
	return c.do(http.MethodPost, c.sessionPath(suffix), body)
}

func (c *wdClient) delete(suffix string) (json.RawMessage, error) {
	return c.do(http.MethodDelete, c.sessionPath(suffix), nil)
}

// wdFind locates one element by CSS selector and returns its element handle id.
func (c *wdClient) wdFind(selector string) (string, error) {
	value, err := c.post("/element", map[string]any{"using": "css selector", "value": selector})
	if err != nil {
		return "", fmt.Errorf("element not found: %w", err)
	}
	var el map[string]any
	if err := json.Unmarshal(value, &el); err != nil {
		return "", fmt.Errorf("unexpected element response: %w", err)
	}
	if id, ok := el[w3cElementKey].(string); ok {
		return id, nil
	}
	return "", fmt.Errorf("element not found: %s", selector)
}

func (c *wdClient) wdFindAll(selector string) ([]string, error) {
	value, err := c.post("/elements", map[string]any{"using": "css selector", "value": selector})
	if err != nil {
		return nil, fmt.Errorf("query failed: %w", err)
	}
	var els []map[string]any
	if err := json.Unmarshal(value, &els); err != nil {
		return nil, fmt.Errorf("unexpected elements response: %w", err)
	}
	var ids []string
	for _, el := range els {
		if id, ok := el[w3cElementKey].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (c *wdClient) eval(script string) (json.RawMessage, error) {
	return c.post("/execute/sync", map[string]any{"script": script, "args": []any{}})
}

// evalSource evaluates arbitrary user source (expressions or statements) by
// handing it to eval inside the WebDriver script body; eval returns the last
// expression's value.
func (c *wdClient) evalSource(source string) (json.RawMessage, error) {
	encoded, err := json.Marshal(source)
	if err != nil {
		return nil, err
	}
	return c.eval("return eval(" + string(encoded) + ");")
}

// lbDriverBin resolves the ladybird-driver binary path.
func lbDriverBin() (string, error) {
	if bin := os.Getenv("RODNEY_LADYBIRD_BIN"); bin != "" {
		return bin, nil
	}
	if home := os.Getenv("RODNEY_LADYBIRD_HOME"); home != "" {
		bin := home + "/bin/ladybird-driver"
		if _, err := os.Stat(bin); err == nil {
			return bin, nil
		}
		return "", fmt.Errorf("ladybird-driver not found at %s (set RODNEY_LADYBIRD_BIN)", bin)
	}
	if bin, err := exec.LookPath("ladybird-driver"); err == nil {
		return bin, nil
	}
	return "", fmt.Errorf("ladybird-driver not found (set RODNEY_LADYBIRD_BIN or RODNEY_LADYBIRD_HOME, or add it to PATH)")
}

// lbDispatch routes a command to the Ladybird backend when the active session
// was started with it. Returns false when the command is unknown so main can
// print the Chrome-path usage error.
func lbDispatch(cmd string, args []string) bool {
	switch cmd {
	case "start":
		lbCmdStart(args)
	case "stop":
		lbCmdStop()
	case "status":
		lbCmdStatus()
	case "open":
		lbCmdOpen(args)
	case "back", "forward":
		lbCmdTraverseHistory(cmd)
	case "reload":
		lbCmdReload()
	case "url":
		lbCmdURL()
	case "title":
		lbCmdTitle()
	case "html":
		lbCmdHTML(args)
	case "text":
		lbCmdText(args)
	case "attr":
		lbCmdAttr(args)
	case "pdf":
		lbCmdPDF(args)
	case "js":
		lbCmdJS(args)
	case "click":
		lbCmdClick(args)
	case "input":
		lbCmdInput(args)
	case "clear":
		lbCmdClear(args)
	case "select", "submit", "download":
		lbCmdJSBacked(cmd, args)
	case "hover":
		lbCmdHover(args)
	case "focus":
		lbCmdFocus(args)
	case "cookie":
		lbCmdCookie(args)
	case "wait":
		lbCmdWait(args)
	case "waitload":
		lbCmdWaitLoad()
	case "sleep":
		cmdSleep(args)
	case "screenshot":
		lbCmdScreenshot(args)
	case "screenshot-el":
		lbCmdScreenshotEl(args)
	case "pages":
		lbCmdPages()
	case "page":
		lbCmdPage(args)
	case "newpage":
		lbCmdNewPage(args)
	case "closepage":
		lbCmdClosePage(args)
	case "exists":
		lbCmdExists(args)
	case "count":
		lbCmdCount(args)
	case "visible":
		lbCmdVisible(args)
	case "assert":
		lbCmdAssert(args)
	case "file", "waitstable", "waitidle", "clear-cache", "ax-tree", "ax-find", "ax-node":
		fatal("rodney %s is not supported for the Ladybird backend yet (see docs/ladybird-adapter-spec.md)", cmd)
	default:
		return false
	}
	return true
}

func lbClient() (*wdClient, *State) {
	s, err := loadState()
	if err != nil {
		fatal("%v", err)
	}
	return &wdClient{base: s.DriverURL, session: s.SessionID}, s
}

// lbWaitForDriver polls GET /status until the driver accepts connections.
func lbWaitForDriver(base string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/status")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("Ladybird WebDriver did not start at %s within %s", base, timeout)
}

func lbStart(headless bool) {
	if s, err := loadState(); err == nil && s.Browser == "ladybird" {
		if _, err := (&wdClient{base: s.DriverURL}).do(http.MethodGet, "/status", nil); err == nil {
			fatal("already connected to a Ladybird WebDriver session at %s (run 'rodney stop' first)", s.DriverURL)
		}
		removeState()
	}

	bin, err := lbDriverBin()
	if err != nil {
		fatal("%v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fatal("failed to find free port for Ladybird WebDriver: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	profileDir := filepath.Join(stateDir(), "ladybird-profile")
	os.MkdirAll(profileDir, 0755)

	cmdArgs := []string{"--listen-address", "127.0.0.1", "--port", strconv.Itoa(port), "--profile-path", profileDir,
		"--disable-sandbox", "--force-cpu-painting"}
	if headless {
		cmdArgs = append([]string{"--headless"}, cmdArgs...)
	}

	driverLog, err := os.OpenFile(filepath.Join(stateDir(), "ladybird-driver.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		fatal("failed to open driver log: %v", err)
	}
	defer driverLog.Close()

	cmd := exec.Command(bin, cmdArgs...)
	setSysProcAttr(cmd)
	cmd.Stdout = driverLog
	cmd.Stderr = driverLog
	if err := cmd.Start(); err != nil {
		fatal("failed to start ladybird-driver: %v", err)
	}
	pid := cmd.Process.Pid
	cmd.Process.Release()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := lbWaitForDriver(base, 30*time.Second); err != nil {
		fatal("%v", err)
	}

	client := &wdClient{base: base}
	value, err := client.do(http.MethodPost, "/session", map[string]any{
		"capabilities": map[string]any{
			"alwaysMatch": map[string]any{"ladybird:headless": headless},
		},
	})
	if err != nil {
		fatal("failed to create Ladybird WebDriver session: %v", err)
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(value, &created); err != nil || created.SessionID == "" {
		fatal("unexpected session response from Ladybird WebDriver")
	}
	client.session = created.SessionID

	state := &State{
		Browser:    "ladybird",
		DriverURL:  base,
		SessionID:  created.SessionID,
		ChromePID:  pid,
		ActivePage: 0,
		DataDir:    profileDir,
	}
	if err := saveState(state); err != nil {
		fatal("failed to save state: %v", err)
	}

	fmt.Printf("Ladybird started (PID %d)\n", pid)
	fmt.Printf("WebDriver URL: %s\n", base)
}

func lbCmdStart(args []string) {
	headless := true
	show := false
	for _, a := range args {
		switch a {
		case "--show":
			show = true
		case "--insecure", "-k":
			fatal("--insecure is not supported for the Ladybird backend yet")
		default:
			fatal("unknown flag: %s\nusage: rodney start [--show] [--browser chrome|ladybird]", a)
		}
	}
	headless = !show
	lbStart(headless)
}

func lbCmdStop() {
	s, err := loadState()
	if err != nil {
		fatal("%v", err)
	}
	client := &wdClient{base: s.DriverURL, session: s.SessionID}
	if _, err := client.delete(""); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not delete WebDriver session: %v\n", err)
	}
	if s.ChromePID > 0 {
		if proc, perr := os.FindProcess(s.ChromePID); perr == nil {
			proc.Signal(syscall.SIGTERM)
		}
	}
	removeState()
	fmt.Println("Ladybird stopped")
}

func lbCmdStatus() {
	s, err := loadState()
	if err != nil {
		fmt.Println("No active browser session")
		return
	}
	client := &wdClient{base: s.DriverURL, session: s.SessionID}
	if _, err := client.get("/window"); err != nil {
		fmt.Printf("Ladybird WebDriver not responding (PID %d, state may be stale)\n", s.ChromePID)
		return
	}
	url, _ := client.get("/url")
	title, _ := client.get("/title")
	fmt.Printf("Ladybird running (PID %d)\n", s.ChromePID)
	fmt.Printf("WebDriver URL: %s\n", s.DriverURL)
	fmt.Printf("Current: %s - %s\n", jsonStr(title), jsonStr(url))
}

func lbCmdOpen(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney open <url>")
	}
	target := args[0]
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	client, _ := lbClient()
	if _, err := client.post("/url", map[string]any{"url": target}); err != nil {
		fatal("navigation failed: %v", err)
	}
	title, err := client.get("/title")
	if err != nil {
		fatal("failed to get title: %v", err)
	}
	fmt.Println(jsonStr(title))
}

func lbCmdTraverseHistory(dir string) {
	client, _ := lbClient()
	suffix := "/back"
	if dir == "forward" {
		suffix = "/forward"
	}
	if _, err := client.post(suffix, nil); err != nil {
		fatal("%s failed: %v", dir, err)
	}
	url, err := client.get("/url")
	if err != nil {
		fatal("failed to get url: %v", err)
	}
	fmt.Println(jsonStr(url))
}

func lbCmdReload() {
	client, _ := lbClient()
	if _, err := client.post("/refresh", nil); err != nil {
		fatal("reload failed: %v", err)
	}
	fmt.Println("Reloaded")
}

func lbCmdURL() {
	client, _ := lbClient()
	value, err := client.get("/url")
	if err != nil {
		fatal("failed to get url: %v", err)
	}
	fmt.Println(jsonStr(value))
}

func lbCmdTitle() {
	client, _ := lbClient()
	value, err := client.get("/title")
	if err != nil {
		fatal("failed to get title: %v", err)
	}
	fmt.Println(jsonStr(value))
}

func lbCmdHTML(args []string) {
	client, _ := lbClient()
	if len(args) > 0 {
		if _, err := client.wdFind(args[0]); err != nil {
			fatal("element not found: %v", err)
		}
		value, err := client.eval(fmt.Sprintf(`return document.querySelector(%q).outerHTML`, args[0]))
		if err != nil {
			fatal("failed to get HTML: %v", err)
		}
		fmt.Println(jsonStr(value))
		return
	}
	value, err := client.get("/source")
	if err != nil {
		fatal("failed to get page source: %v", err)
	}
	fmt.Println(jsonStr(value))
}

func lbCmdText(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney text <selector>")
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	value, err := client.get("/element/" + el + "/text")
	if err != nil {
		fatal("failed to get text: %v", err)
	}
	fmt.Println(jsonStr(value))
}

func lbCmdAttr(args []string) {
	if len(args) < 2 {
		fatal("usage: rodney attr <selector> <attribute>")
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	value, err := client.get("/element/" + el + "/attribute/" + args[1])
	if err != nil {
		fatal("attribute %q not found: %v", args[1], err)
	}
	fmt.Println(jsonStr(value))
}

func lbCmdPDF(args []string) {
	file := "page.pdf"
	if len(args) > 0 {
		file = args[0]
	}
	client, _ := lbClient()
	value, err := client.post("/print", map[string]any{})
	if err != nil {
		fatal("failed to generate PDF: %v", err)
	}
	data, err := base64.StdEncoding.DecodeString(jsonStr(value))
	if err != nil {
		fatal("failed to decode PDF: %v", err)
	}
	if err := os.WriteFile(file, data, 0644); err != nil {
		fatal("failed to write PDF: %v", err)
	}
	fmt.Printf("Saved %s (%d bytes)\n", file, len(data))
}

// formatJSONValue mirrors cmdJS's output formatting for JSON-encoded values.
func formatJSONValue(raw string, pretty bool) string {
	switch {
	case raw == "null" || raw == "undefined":
		return raw
	case raw == "true" || raw == "false":
		return raw
	case len(raw) > 0 && raw[0] == '"':
		var s string
		if err := json.Unmarshal([]byte(raw), &s); err == nil {
			return s
		}
		return raw
	case len(raw) > 0 && (raw[0] == '{' || raw[0] == '[') && pretty:
		var buf bytes.Buffer
		if json.Indent(&buf, []byte(raw), "", "  ") == nil {
			return buf.String()
		}
		return raw
	default:
		return raw
	}
}

func lbCmdJS(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney js <expression>")
	}
	expr := strings.Join(args, " ")
	client, _ := lbClient()
	value, err := client.evalSource(expr)
	if err != nil {
		fatal("JS error: %v", err)
	}
	fmt.Println(formatJSONValue(string(value), true))
}

func lbCmdAssert(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney assert <js-expression> [expected] [--message msg]")
	}
	expr, expected, message := parseAssertArgs(args)
	if expr == "" {
		fatal("usage: rodney assert <js-expression> [expected] [--message msg]")
	}
	client, _ := lbClient()
	value, err := client.evalSource(expr)
	if err != nil {
		fatal("JS error: %v", err)
	}
	raw := string(value)
	actual := formatJSONValue(raw, true)
	if expected != nil {
		if actual == *expected {
			fmt.Println("pass")
			os.Exit(0)
		}
		fmt.Println(formatAssertFail(actual, expected, message))
		os.Exit(1)
	}
	switch raw {
	case "false", "0", "null", "undefined", `""`:
		fmt.Println(formatAssertFail(actual, nil, message))
		os.Exit(1)
	default:
		fmt.Println("pass")
		os.Exit(0)
	}
}

func lbCmdClick(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney click <selector>")
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	if _, err := client.post("/element/"+el+"/click", nil); err != nil {
		fatal("click failed: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	fmt.Println("Clicked")
}

func lbCmdInput(args []string) {
	if len(args) < 2 {
		fatal("usage: rodney input <selector> <text>")
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	text := strings.Join(args[1:], "")
	if _, err := client.post("/element/"+el+"/clear", nil); err != nil {
		fatal("failed to clear input: %v", err)
	}
	if _, err := client.post("/element/"+el+"/value", map[string]any{"text": text}); err != nil {
		fatal("failed to type: %v", err)
	}
	fmt.Printf("Typed: %s\n", text)
}

func lbCmdClear(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney clear <selector>")
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	if _, err := client.post("/element/"+el+"/clear", nil); err != nil {
		fatal("failed to clear: %v", err)
	}
	fmt.Println("Cleared")
}

// lbCmdJSBacked reuses Rodney's existing JS approach for select/submit/download,
// which today already run through page.Eval on the Chrome path.
func lbCmdJSBacked(cmd string, args []string) {
	client, _ := lbClient()
	switch cmd {
	case "select":
		if len(args) < 2 {
			fatal("usage: rodney select <selector> <value>")
		}
		js := fmt.Sprintf(`const el = document.querySelector(%q);
if (!el) throw new Error('element not found');
el.value = %q;
el.dispatchEvent(new Event('change', {bubbles: true}));
return el.value;`, args[0], args[1])
		value, err := client.eval(js)
		if err != nil {
			fatal("select failed: %v", err)
		}
		fmt.Printf("Selected: %s\n", jsonStr(value))
	case "submit":
		if len(args) < 1 {
			fatal("usage: rodney submit <selector>")
		}
		if _, err := client.eval(fmt.Sprintf(`return document.querySelector(%q).submit()`, args[0])); err != nil {
			fatal("submit failed: %v", err)
		}
		fmt.Println("Submitted")
	case "download":
		lbCmdDownload(args)
	}
}

func lbCmdDownload(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney download <selector> [file|-]")
	}
	selector := args[0]
	outFile := ""
	if len(args) > 1 {
		outFile = args[1]
	}
	client, _ := lbClient()
	el, err := client.wdFind(selector)
	if err != nil {
		fatal("element not found: %v", err)
	}
	urlStr := ""
	for _, attr := range []string{"href", "src"} {
		value, err := client.get("/element/" + el + "/attribute/" + attr)
		if err == nil && jsonStr(value) != "" {
			urlStr = jsonStr(value)
			break
		}
	}
	if urlStr == "" {
		fatal("element has no href or src attribute")
	}

	var data []byte
	if strings.HasPrefix(urlStr, "data:") {
		data, err = decodeDataURL(urlStr)
		if err != nil {
			fatal("failed to decode data URL: %v", err)
		}
	} else {
		js := fmt.Sprintf(`const done = arguments[arguments.length - 1];
(async () => {
	const resp = await fetch(%q);
	if (!resp.ok) throw new Error('HTTP ' + resp.status);
	const buf = await resp.arrayBuffer();
	const bytes = new Uint8Array(buf);
	let binary = '';
	for (let i = 0; i < bytes.length; i++) {
		binary += String.fromCharCode(bytes[i]);
	}
	done(btoa(binary));
})();`, urlStr)
		value, err := client.post("/execute/async", map[string]any{
			"script": js,
			"args":   []any{},
		})
		if err != nil {
			fatal("download failed: %v", err)
		}
		data, err = base64.StdEncoding.DecodeString(jsonStr(value))
		if err != nil {
			fatal("failed to decode response: %v", err)
		}
	}

	if outFile == "-" {
		os.Stdout.Write(data)
		return
	}
	if outFile == "" {
		outFile = inferDownloadFilename(urlStr)
	}
	if err := os.WriteFile(outFile, data, 0644); err != nil {
		fatal("failed to write file: %v", err)
	}
	fmt.Printf("Saved %s (%d bytes)\n", outFile, len(data))
}

func lbCmdHover(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney hover <selector>")
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	rect, err := client.get("/element/" + el + "/rect")
	if err != nil {
		fatal("hover failed: %v", err)
	}
	var r struct {
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	}
	if err := json.Unmarshal(rect, &r); err != nil {
		fatal("hover failed: %v", err)
	}
	actions := map[string]any{
		"actions": []any{map[string]any{
			"type":       "pointer",
			"id":         "mouse",
			"parameters": map[string]any{"pointerType": "mouse"},
			"actions": []any{map[string]any{
				"type":     "pointerMove",
				"duration": 100,
				"origin":   map[string]any{w3cElementKey: el},
				"x":        r.Width / 2,
				"y":        r.Height / 2,
			}},
		}},
	}
	if _, err := client.post("/actions", actions); err != nil {
		fatal("hover failed: %v", err)
	}
	fmt.Println("Hovered")
}

func lbCmdFocus(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney focus <selector>")
	}
	client, _ := lbClient()
	if _, err := client.eval(fmt.Sprintf(`return document.querySelector(%q).focus()`, args[0])); err != nil {
		fatal("focus failed: %v", err)
	}
	fmt.Println("Focused")
}

func lbCmdCookie(args []string) {
	if len(args) == 0 {
		fatal("usage: rodney cookie <subcommand>")
	}
	switch args[0] {
	case "set":
		lbCmdCookieSet(args[1:])
	case "list":
		lbCmdCookieList(args[1:])
	case "get":
		lbCmdCookieGet(args[1:])
	case "delete":
		lbCmdCookieDelete(args[1:])
	default:
		fatal("unknown cookie subcommand: %s\nusage: rodney cookie <set|list|get|delete>", args[0])
	}
}

func lbCmdCookieSet(args []string) {
	opts, err := parseCookieSetArgs(args)
	if err != nil {
		fatal("%s", err)
	}
	client, _ := lbClient()
	cookie := map[string]any{
		"name":  opts.Name,
		"value": opts.Value,
		"path":  opts.Path,
	}
	if opts.Domain != "" {
		cookie["domain"] = opts.Domain
	}
	if opts.Secure {
		cookie["secure"] = true
	}
	if opts.HTTPOnly {
		cookie["httpOnly"] = true
	}
	if opts.SameSite != "" {
		cookie["sameSite"] = string(opts.SameSite)
	}
	if _, err := client.post("/cookie", map[string]any{"cookie": cookie}); err != nil {
		fatal("failed to set cookie: %v", err)
	}
	fmt.Printf("Set cookie %s for %s\n", opts.Name, opts.Domain)
}

func lbCmdCookieList(args []string) {
	if len(args) > 0 {
		fatal("usage: rodney cookie list")
	}
	client, _ := lbClient()
	value, err := client.get("/cookie")
	if err != nil {
		fatal("failed to list cookies: %v", err)
	}
	var cookies []struct {
		Name     string `json:"name"`
		Value    string `json:"value"`
		Domain   string `json:"domain"`
		Path     string `json:"path"`
		Secure   bool   `json:"secure"`
		HTTPOnly bool   `json:"httpOnly"`
	}
	if err := json.Unmarshal(value, &cookies); err != nil {
		fatal("failed to parse cookies: %v", err)
	}
	if len(cookies) == 0 {
		return
	}
	var sb strings.Builder
	for _, c := range cookies {
		sb.WriteString(c.Name)
		sb.WriteString("=")
		sb.WriteString(c.Value)
		sb.WriteString("\n")
	}
	fmt.Print(sb.String())
}

func lbCmdCookieGet(args []string) {
	opts, err := parseCookieGetArgs(args)
	if err != nil {
		fatal("%s", err)
	}
	client, _ := lbClient()
	value, err := client.get("/cookie/" + opts.Name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cookie not found: %s\n", opts.Name)
		os.Exit(1)
	}
	var cookie struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(value, &cookie); err != nil {
		fatal("failed to parse cookie: %v", err)
	}
	fmt.Println(cookie.Value)
}

func lbCmdCookieDelete(args []string) {
	opts, err := parseCookieDeleteArgs(args)
	if err != nil {
		fatal("%s", err)
	}
	client, _ := lbClient()
	suffix := "/cookie/" + opts.Name
	if _, err := client.delete(suffix); err != nil {
		fatal("failed to delete cookie: %v", err)
	}
	fmt.Printf("Deleted cookie %s for %s\n", opts.Name, opts.Domain)
}

func lbCmdWait(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney wait <selector>")
	}
	client, _ := lbClient()
	deadline := time.Now().Add(defaultTimeout)
	for {
		if _, err := client.wdFind(args[0]); err == nil {
			fmt.Println("Element visible")
			return
		}
		if time.Now().After(deadline) {
			fatal("element not found: %s", args[0])
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func lbCmdWaitLoad() {
	client, _ := lbClient()
	deadline := time.Now().Add(defaultTimeout)
	for {
		value, err := client.eval(`return document.readyState`)
		if err == nil && jsonStr(value) == "complete" {
			fmt.Println("Page loaded")
			return
		}
		if time.Now().After(deadline) {
			fatal("page load timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func lbCmdScreenshot(args []string) {
	fs := flag.NewFlagSet("screenshot", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	width := fs.Int("width", 1280, "")
	fs.IntVar(width, "w", 1280, "")
	height := fs.Int("height", 0, "")
	fs.IntVar(height, "h", 0, "")
	if err := fs.Parse(args); err != nil {
		fatal("%v", err)
	}
	fullPage := true
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "height" || f.Name == "h" {
			fullPage = false
		}
	})
	var file string
	if fs.NArg() > 0 {
		file = fs.Arg(0)
	} else {
		file = nextAvailableFile("screenshot", ".png")
	}
	client, _ := lbClient()
	viewportHeight := *height
	if viewportHeight == 0 {
		viewportHeight = 720
	}
	if _, err := client.post("/window/rect", map[string]any{
		"width":  *width,
		"height": viewportHeight,
	}); err != nil {
		fatal("failed to set viewport: %v", err)
	}
	if fullPage {
		fmt.Fprintln(os.Stderr, "note: Ladybird backend screenshots are viewport-scoped (full-page not supported yet)")
	}
	lbCapture(client, "/screenshot", file)
}

func lbCmdScreenshotEl(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney screenshot-el <selector> [file]")
	}
	file := "element.png"
	if len(args) > 1 {
		file = args[1]
	}
	client, _ := lbClient()
	el, err := client.wdFind(args[0])
	if err != nil {
		fatal("element not found: %v", err)
	}
	lbCapture(client, "/element/"+el+"/screenshot", file)
}

func lbCapture(client *wdClient, suffix, file string) {
	value, err := client.get(suffix)
	if err != nil {
		fatal("screenshot failed: %v", err)
	}
	data, err := base64.StdEncoding.DecodeString(jsonStr(value))
	if err != nil {
		fatal("failed to decode screenshot: %v", err)
	}
	if err := os.WriteFile(file, data, 0644); err != nil {
		fatal("failed to write screenshot: %v", err)
	}
	fmt.Println(file)
}

func lbCurrentWindow(client *wdClient) string {
	value, err := client.get("/window")
	if err != nil {
		fatal("failed to get current window: %v", err)
	}
	return jsonStr(value)
}

func lbCmdPages() {
	client, _ := lbClient()
	value, err := client.get("/window/handles")
	if err != nil {
		fatal("failed to list pages: %v", err)
	}
	var handles []string
	if err := json.Unmarshal(value, &handles); err != nil {
		fatal("failed to list pages: %v", err)
	}
	current := lbCurrentWindow(client)
	for i, h := range handles {
		marker := " "
		if h == current {
			marker = "*"
		}
		fmt.Printf("%s [%d] %s\n", marker, i, h)
	}
}

func lbCmdPage(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney page <index>")
	}
	idx, err := strconv.Atoi(args[0])
	if err != nil {
		fatal("invalid index: %v", err)
	}
	client, _ := lbClient()
	value, err := client.get("/window/handles")
	if err != nil {
		fatal("failed to list pages: %v", err)
	}
	var handles []string
	if err := json.Unmarshal(value, &handles); err != nil {
		fatal("failed to list pages: %v", err)
	}
	if idx < 0 || idx >= len(handles) {
		fatal("page index %d out of range (0-%d)", idx, len(handles)-1)
	}
	if _, err := client.post("/window", map[string]any{"handle": handles[idx]}); err != nil {
		fatal("failed to switch page: %v", err)
	}
	fmt.Printf("Switched to [%d] %s\n", idx, handles[idx])
}

func lbCmdNewPage(args []string) {
	client, _ := lbClient()
	payload := map[string]any{"type": "tab"}
	if len(args) > 0 {
		target := args[0]
		if !strings.Contains(target, "://") {
			target = "http://" + target
		}
		payload["url"] = target
	}
	value, err := client.post("/window/new", payload)
	if err != nil {
		fatal("failed to open new page: %v", err)
	}
	var created struct {
		Handle string `json:"handle"`
	}
	if err := json.Unmarshal(value, &created); err != nil || created.Handle == "" {
		fatal("unexpected new window response")
	}
	fmt.Printf("Opened [%s]\n", created.Handle)
}

func lbCmdClosePage(args []string) {
	client, _ := lbClient()
	value, err := client.get("/window/handles")
	if err != nil {
		fatal("failed to list pages: %v", err)
	}
	var handles []string
	if err := json.Unmarshal(value, &handles); err != nil {
		fatal("failed to list pages: %v", err)
	}
	if len(handles) <= 1 {
		fatal("cannot close the last page")
	}
	current := lbCurrentWindow(client)
	idx := -1
	if len(args) > 0 {
		idx, err = strconv.Atoi(args[0])
		if err != nil {
			fatal("invalid index: %v", err)
		}
		if idx < 0 || idx >= len(handles) {
			fatal("page index %d out of range", idx)
		}
	} else {
		for i, h := range handles {
			if h == current {
				idx = i
				break
			}
		}
	}
	if _, err := client.delete("/window"); err != nil {
		fatal("failed to close page: %v", err)
	}
	fmt.Printf("Closed page %d\n", idx)
}

func lbCmdExists(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney exists <selector>")
	}
	client, _ := lbClient()
	if _, err := client.wdFind(args[0]); err == nil {
		fmt.Println("true")
		os.Exit(0)
	}
	fmt.Println("false")
	os.Exit(1)
}

func lbCmdCount(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney count <selector>")
	}
	client, _ := lbClient()
	els, err := client.wdFindAll(args[0])
	if err != nil {
		fatal("query failed: %v", err)
	}
	fmt.Println(len(els))
}

func lbCmdVisible(args []string) {
	if len(args) < 1 {
		fatal("usage: rodney visible <selector>")
	}
	client, _ := lbClient()
	js := fmt.Sprintf(`const el = document.querySelector(%q);
if (!el) return false;
const style = window.getComputedStyle(el);
return style.display !== 'none' && style.visibility !== 'hidden' && el.getClientRects().length > 0;`, args[0])
	value, err := client.eval(js)
	if err != nil {
		fmt.Println("false")
		os.Exit(1)
	}
	if jsonStr(value) == "true" {
		fmt.Println("true")
		os.Exit(0)
	}
	fmt.Println("false")
	os.Exit(1)
}

// jsonStr extracts a JSON string value from a WebDriver value payload.
func jsonStr(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

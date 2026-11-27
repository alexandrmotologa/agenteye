package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/ws"
)

type cdpRequest struct {
	ID        int64  `json:"id"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string {
	return fmt.Sprintf("cdp error %d: %s", e.Code, e.Message)
}

type cdpIncoming struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

// EventHandler receives asynchronous CDP domain events.
type EventHandler func(method string, params json.RawMessage)

// CDPClient is a pure Go Chrome DevTools Protocol driver over WebSocket.
type CDPClient struct {
	conn      *ws.Conn
	cmd       *exec.Cmd
	tempDir   string
	nextID    atomic.Int64
	pendingMu sync.Mutex
	pending   map[int64]chan cdpIncoming
	eventsMu  sync.RWMutex
	handlers  map[string][]EventHandler
	sessionID string
	viewport  Viewport
	mouseX    float64
	mouseY    float64
	issuesMu  sync.Mutex
	issues    []RuntimeIssue
	closed    atomic.Bool
	doneCh    chan struct{}
}

var devToolsRegex = regexp.MustCompile(`DevTools listening on (ws://[^\s]+)`)

// Launch starts a headless Chromium/Chrome process or connects to an existing CDP endpoint.
func Launch(ctx context.Context, opts LaunchOptions) (*CDPClient, error) {
	if opts.Viewport.Width <= 0 {
		opts.Viewport = Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1}
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}

	var (
		wsURL   string
		cmd     *exec.Cmd
		tempDir string
		err     error
	)

	if opts.CDPURL != "" {
		wsURL, err = resolveTargetWSURL(ctx, opts.CDPURL)
		if err != nil {
			return nil, err
		}
	} else {
		bin := opts.BinaryPath
		if bin == "" {
			bin, err = FindBrowserBinary()
			if err != nil {
				return nil, err
			}
		}

		tempDir, err = os.MkdirTemp("", "agenteye-chrome-*")
		if err != nil {
			return nil, fmt.Errorf("create temp profile dir: %w", err)
		}

		args := []string{
			"--remote-debugging-port=0",
			"--user-data-dir=" + tempDir,
			"--no-first-run",
			"--no-default-browser-check",
			"--disable-background-networking",
			"--disable-renderer-backgrounding",
			"--disable-backgrounding-occluded-windows",
			"--disable-dev-shm-usage",
			"--mute-audio",
			fmt.Sprintf("--window-size=%d,%d", opts.Viewport.Width, opts.Viewport.Height),
		}
		if opts.Headless {
			args = append(args, "--headless=new", "--disable-gpu")
		}
		args = append(args, "about:blank")

		cmd = exec.Command(bin, args...)
		stderr, err := cmd.StderrPipe()
		if err != nil {
			_ = os.RemoveAll(tempDir)
			return nil, fmt.Errorf("pipe chrome stderr: %w", err)
		}
		if err := cmd.Start(); err != nil {
			_ = os.RemoveAll(tempDir)
			return nil, fmt.Errorf("start chrome (%s): %w", bin, err)
		}

		browserWS, err := waitForDevToolsURL(ctx, stderr, tempDir)
		if err != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			_ = os.RemoveAll(tempDir)
			return nil, err
		}
		wsURL, err = resolvePageFromBrowserWS(ctx, browserWS)
		if err != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
			_ = os.RemoveAll(tempDir)
			return nil, err
		}
	}

	conn, err := ws.Dial(ctx, wsURL)
	if err != nil {
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return nil, fmt.Errorf("connect cdp ws: %w", err)
	}

	c := &CDPClient{
		conn:     conn,
		cmd:      cmd,
		tempDir:  tempDir,
		pending:  make(map[int64]chan cdpIncoming),
		handlers: make(map[string][]EventHandler),
		viewport: opts.Viewport,
		doneCh:   make(chan struct{}),
	}
	go c.readLoop()

	if err := c.enableCoreDomains(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	c.attachRuntimeTelemetry()
	if opts.StorageStatePath != "" {
		if err := c.LoadStorageState(ctx, opts.StorageStatePath); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("load storage state: %w", err)
		}
	}
	if err := c.SetViewport(ctx, opts.Viewport); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func waitForDevToolsURL(ctx context.Context, stderr io.Reader, userDataDir string) (string, error) {
	urlCh := make(chan string, 1)
	errCh := make(chan error, 1)

	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			if m := devToolsRegex.FindStringSubmatch(line); len(m) == 2 {
				select {
				case urlCh <- m[1]:
				default:
				}
				return
			}
		}
		if err := scanner.Err(); err != nil {
			errCh <- err
		}
	}()

	activePortPath := filepath.Join(userDataDir, "DevToolsActivePort")
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()

	for {
		select {
		case u := <-urlCh:
			return u, nil
		case err := <-errCh:
			return "", fmt.Errorf("read chrome stderr: %w", err)
		case <-ticker.C:
			if data, err := os.ReadFile(activePortPath); err == nil {
				lines := strings.Split(strings.TrimSpace(string(data)), "\n")
				if len(lines) >= 2 {
					port := strings.TrimSpace(lines[0])
					path := strings.TrimSpace(lines[1])
					if port != "" && path != "" {
						return fmt.Sprintf("ws://127.0.0.1:%s%s", port, path), nil
					}
				}
			}
		case <-timeout.C:
			return "", errors.New("timed out waiting for Chrome DevTools endpoint")
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func resolvePageFromBrowserWS(ctx context.Context, browserWS string) (string, error) {
	// Extract host:port from ws://127.0.0.1:PORT/devtools/browser/...
	trimmed := strings.TrimPrefix(browserWS, "ws://")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) == 0 || parts[0] == "" {
		return browserWS, nil
	}
	httpBase := "http://" + parts[0]
	if pageWS, err := fetchFirstPageTarget(ctx, httpBase); err == nil && pageWS != "" {
		return pageWS, nil
	}
	return browserWS, nil
}

func resolveTargetWSURL(ctx context.Context, raw string) (string, error) {
	if strings.HasPrefix(raw, "ws://") || strings.HasPrefix(raw, "wss://") {
		if strings.Contains(raw, "/devtools/page/") {
			return raw, nil
		}
		return resolvePageFromBrowserWS(ctx, raw)
	}
	return fetchFirstPageTarget(ctx, strings.TrimRight(raw, "/"))
}

func fetchFirstPageTarget(ctx context.Context, httpBase string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, httpBase+"/json/list", nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var targets []struct {
		ID                   string `json:"id"`
		Type                 string `json:"type"`
		URL                  string `json:"url"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return "", err
	}
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" {
			return t.WebSocketDebuggerURL, nil
		}
	}
	// Create a new target if none exists
	newReq, err := http.NewRequestWithContext(ctx, http.MethodPut, httpBase+"/json/new?about:blank", nil)
	if err != nil {
		return "", err
	}
	newResp, err := client.Do(newReq)
	if err != nil {
		return "", err
	}
	defer newResp.Body.Close()
	var created struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(newResp.Body).Decode(&created); err != nil {
		return "", err
	}
	if created.WebSocketDebuggerURL == "" {
		return "", errors.New("no debuggable page target returned by Chrome")
	}
	return created.WebSocketDebuggerURL, nil
}

// FindBrowserBinary locates Chrome, Chromium, Edge, or Playwright's headless shell on the host.
func FindBrowserBinary() (string, error) {
	if envBin := os.Getenv("AGENTEYE_CHROME_BIN"); envBin != "" {
		if _, err := os.Stat(envBin); err == nil {
			return envBin, nil
		}
	}

	var candidates []string
	switch runtime.GOOS {
	case "windows":
		pf := os.Getenv("ProgramFiles")
		pfx86 := os.Getenv("ProgramFiles(x86)")
		localApp := os.Getenv("LOCALAPPDATA")
		candidates = append(candidates,
			filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(pfx86, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(localApp, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(pfx86, "Microsoft", "Edge", "Application", "msedge.exe"),
		)
		if localApp != "" {
			pwMatches, _ := filepath.Glob(filepath.Join(localApp, "ms-playwright", "chromium-*", "chrome-win*", "chrome.exe"))
			candidates = append(candidates, pwMatches...)
		}
	case "darwin":
		candidates = append(candidates,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		)
	default:
		candidates = append(candidates,
			"google-chrome",
			"google-chrome-stable",
			"chromium",
			"chromium-browser",
			"microsoft-edge",
		)
	}

	for _, c := range candidates {
		if c == "" {
			continue
		}
		if filepath.IsAbs(c) {
			if _, err := os.Stat(c); err == nil {
				return c, nil
			}
		} else if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}

	return "", errors.New("no Chrome, Chromium, or Edge binary found; set AGENTEYE_CHROME_BIN or --chrome-bin")
}

func (c *CDPClient) enableCoreDomains(ctx context.Context) error {
	for _, method := range []string{"Page.enable", "Runtime.enable", "DOM.enable", "Log.enable", "Network.enable"} {
		if err := c.Call(ctx, method, nil, nil); err != nil {
			// Log/Network may not exist on non-page targets; keep core domains strict.
			if method == "Page.enable" || method == "Runtime.enable" || method == "DOM.enable" {
				return fmt.Errorf("enable %s: %w", method, err)
			}
		}
	}
	return nil
}

func (c *CDPClient) attachRuntimeTelemetry() {
	c.Subscribe("Runtime.exceptionThrown", func(_ string, params json.RawMessage) {
		var ev struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				URL       string `json:"url"`
				Exception *struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if err := json.Unmarshal(params, &ev); err != nil {
			return
		}
		msg := ev.ExceptionDetails.Text
		if ev.ExceptionDetails.Exception != nil && ev.ExceptionDetails.Exception.Description != "" {
			msg = ev.ExceptionDetails.Exception.Description
		}
		c.recordIssue(RuntimeIssue{
			Kind:      "js_exception",
			Message:   msg,
			URL:       ev.ExceptionDetails.URL,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
	})

	c.Subscribe("Log.entryAdded", func(_ string, params json.RawMessage) {
		var ev struct {
			Entry struct {
				Level string `json:"level"`
				Text  string `json:"text"`
				URL   string `json:"url"`
			} `json:"entry"`
		}
		if err := json.Unmarshal(params, &ev); err != nil {
			return
		}
		if ev.Entry.Level == "error" {
			c.recordIssue(RuntimeIssue{
				Kind:      "console_error",
				Message:   ev.Entry.Text,
				URL:       ev.Entry.URL,
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			})
		}
	})

	c.Subscribe("Network.responseReceived", func(_ string, params json.RawMessage) {
		var ev struct {
			Response struct {
				URL        string `json:"url"`
				Status     int    `json:"status"`
				StatusText string `json:"statusText"`
			} `json:"response"`
		}
		if err := json.Unmarshal(params, &ev); err != nil {
			return
		}
		if ev.Response.Status >= 400 {
			c.recordIssue(RuntimeIssue{
				Kind:      "network_error",
				Message:   fmt.Sprintf("HTTP %d %s", ev.Response.Status, ev.Response.StatusText),
				URL:       ev.Response.URL,
				Status:    ev.Response.Status,
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			})
		}
	})
}

func (c *CDPClient) recordIssue(issue RuntimeIssue) {
	c.issuesMu.Lock()
	defer c.issuesMu.Unlock()
	if len(c.issues) >= 100 {
		c.issues = c.issues[1:]
	}
	c.issues = append(c.issues, issue)
}

// DrainRuntimeIssues returns recorded console, JS exception, and HTTP >= 400 errors since last drain.
func (c *CDPClient) DrainRuntimeIssues() []RuntimeIssue {
	c.issuesMu.Lock()
	defer c.issuesMu.Unlock()
	if len(c.issues) == 0 {
		return nil
	}
	out := make([]RuntimeIssue, len(c.issues))
	copy(out, c.issues)
	c.issues = nil
	return out
}

// TypeText inserts literal text into the currently focused element via CDP Input.insertText.
func (c *CDPClient) TypeText(ctx context.Context, text string) error {
	return c.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}

// Subscribe registers an event listener for a CDP method (e.g. "Page.screencastFrame").
func (c *CDPClient) Subscribe(method string, handler EventHandler) {
	c.eventsMu.Lock()
	defer c.eventsMu.Unlock()
	c.handlers[method] = append(c.handlers[method], handler)
}

func (c *CDPClient) readLoop() {
	defer close(c.doneCh)
	for {
		_, payload, err := c.conn.ReadMessage()
		if err != nil {
			c.failAllPending(err)
			return
		}
		var msg cdpIncoming
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		if msg.ID != 0 {
			c.pendingMu.Lock()
			ch, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.pendingMu.Unlock()
			if ok {
				ch <- msg
			}
			continue
		}
		if msg.Method != "" {
			c.eventsMu.RLock()
			listeners := append([]EventHandler(nil), c.handlers[msg.Method]...)
			c.eventsMu.RUnlock()
			for _, fn := range listeners {
				go fn(msg.Method, msg.Params)
			}
		}
	}
}

func (c *CDPClient) failAllPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for id, ch := range c.pending {
		ch <- cdpIncoming{ID: id, Error: &cdpError{Code: -1, Message: err.Error()}}
		delete(c.pending, id)
	}
}

// Call executes a synchronous CDP command and unmarshals result into out when non-nil.
func (c *CDPClient) Call(ctx context.Context, method string, params any, out any) error {
	if c.closed.Load() {
		return errors.New("cdp client is closed")
	}
	id := c.nextID.Add(1)
	req := cdpRequest{
		ID:        id,
		Method:    method,
		Params:    params,
		SessionID: c.sessionID,
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}

	ch := make(chan cdpIncoming, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	if err := c.conn.WriteText(raw); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return fmt.Errorf("send %s: %w", method, err)
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-c.doneCh:
		return errors.New("cdp connection closed")
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return ctx.Err()
	}
}

// Navigate loads a URL and waits for document readyState complete + network settle.
func (c *CDPClient) Navigate(ctx context.Context, targetURL string) error {
	loadDone := make(chan struct{}, 1)
	c.Subscribe("Page.loadEventFired", func(_ string, _ json.RawMessage) {
		select {
		case loadDone <- struct{}{}:
		default:
		}
	})

	var navRes struct {
		FrameID   string `json:"frameId"`
		ErrorText string `json:"errorText"`
	}
	if err := c.Call(ctx, "Page.navigate", map[string]any{"url": targetURL}, &navRes); err != nil {
		return err
	}
	if navRes.ErrorText != "" {
		return fmt.Errorf("navigation failed (%s): %s", targetURL, navRes.ErrorText)
	}

	select {
	case <-loadDone:
	case <-time.After(8 * time.Second):
	case <-ctx.Done():
		return ctx.Err()
	}

	// Wait briefly for SPA hydration / layout stabilization.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		var ready string
		if err := c.Evaluate(ctx, "document.readyState", &ready); err == nil && ready == "complete" {
			break
		}
		select {
		case <-time.After(60 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	time.Sleep(150 * time.Millisecond)
	return nil
}

// SetViewport updates Emulation device metrics for responsive audits and capture.
func (c *CDPClient) SetViewport(ctx context.Context, vp Viewport) error {
	scale := vp.Scale
	if scale <= 0 {
		scale = 1
	}
	err := c.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             vp.Width,
		"height":            vp.Height,
		"deviceScaleFactor": scale,
		"mobile":            vp.Mobile,
	}, nil)
	if err == nil {
		c.viewport = vp
	}
	return err
}

// CurrentURL returns window.location.href from the active page.
func (c *CDPClient) CurrentURL(ctx context.Context) (string, error) {
	var href string
	err := c.Evaluate(ctx, "window.location.href", &href)
	return href, err
}

// Evaluate runs a JavaScript expression in the page context and unmarshals its JSON value.
func (c *CDPClient) Evaluate(ctx context.Context, expr string, out any) error {
	var res struct {
		Result struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	err := c.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  true,
	}, &res)
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("js exception: %s", res.ExceptionDetails.Text)
	}
	if out != nil && len(res.Result.Value) > 0 && string(res.Result.Value) != "undefined" {
		return json.Unmarshal(res.Result.Value, out)
	}
	return nil
}

// Hover moves the pointer smoothly along a cubic Bezier trajectory to (x, y).
func (c *CDPClient) Hover(ctx context.Context, x, y float64) error {
	return c.moveMouseBezier(ctx, x, y, 8)
}

// Click moves the pointer along a cubic Bezier curve to (x, y) and dispatches mouse press/release.
func (c *CDPClient) Click(ctx context.Context, x, y float64) error {
	if err := c.moveMouseBezier(ctx, x, y, 10); err != nil {
		return err
	}
	for _, evtType := range []string{"mousePressed", "mouseReleased"} {
		if err := c.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type":       evtType,
			"x":          x,
			"y":          y,
			"button":     "left",
			"clickCount": 1,
		}, nil); err != nil {
			return err
		}
		time.Sleep(22 * time.Millisecond)
	}
	time.Sleep(120 * time.Millisecond)
	return nil
}

func (c *CDPClient) moveMouseBezier(ctx context.Context, dstX, dstY float64, steps int) error {
	srcX, srcY := c.mouseX, c.mouseY
	if steps < 2 {
		steps = 2
	}
	dx := dstX - srcX
	dy := dstY - srcY
	// Subtle organic curve control points.
	cp1x := srcX + dx*0.25 - dy*0.06
	cp1y := srcY + dy*0.25 + dx*0.06
	cp2x := srcX + dx*0.75 + dy*0.04
	cp2y := srcY + dy*0.75 - dx*0.04

	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		u := 1 - t
		x := u*u*u*srcX + 3*u*u*t*cp1x + 3*u*t*t*cp2x + t*t*t*dstX
		y := u*u*u*srcY + 3*u*u*t*cp1y + 3*u*t*t*cp2y + t*t*t*dstY
		x = math.Round(x*10) / 10
		y = math.Round(y*10) / 10
		if err := c.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseMoved",
			"x":    x,
			"y":    y,
		}, nil); err != nil {
			return err
		}
		time.Sleep(8 * time.Millisecond)
	}
	c.mouseX, c.mouseY = dstX, dstY
	return nil
}

// Fill focuses an input at (x, y), clears existing text, and types characters naturally.
func (c *CDPClient) Fill(ctx context.Context, x, y float64, selector, text string) error {
	if x > 0 || y > 0 {
		if err := c.Click(ctx, x, y); err != nil {
			return err
		}
	}
	if selector != "" {
		clearJS := fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (el) {
				el.focus();
				if ('value' in el) {
					el.value = '';
					el.dispatchEvent(new Event('input', { bubbles: true }));
				}
			}
		})()`, selector)
		_ = c.Evaluate(ctx, clearJS, nil)
	}
	if err := c.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil); err != nil {
		return err
	}
	if selector != "" {
		commitJS := fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (el) {
				el.dispatchEvent(new Event('input', { bubbles: true }));
				el.dispatchEvent(new Event('change', { bubbles: true }));
			}
		})()`, selector)
		_ = c.Evaluate(ctx, commitJS, nil)
	}
	return nil
}

// SelectOption chooses an option by value or visible label on a <select> element.
func (c *CDPClient) SelectOption(ctx context.Context, selector, value string) error {
	js := fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		if (!el) return false;
		for (const opt of el.options) {
			if (opt.value === %q || opt.text.trim().toLowerCase() === %q.toLowerCase()) {
				el.value = opt.value;
				el.dispatchEvent(new Event('input', { bubbles: true }));
				el.dispatchEvent(new Event('change', { bubbles: true }));
				return true;
			}
		}
		return false;
	})()`, selector, value, value)
	var ok bool
	if err := c.Evaluate(ctx, js, &ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("option %q not found in %s", value, selector)
	}
	return nil
}

// PressKey dispatches keyDown and keyUp events for named keys such as Enter, Tab, or Escape.
func (c *CDPClient) PressKey(ctx context.Context, key string) error {
	code := key
	if key == "Enter" {
		code = "Enter"
	}
	for _, typ := range []string{"keyDown", "keyUp"} {
		if err := c.Call(ctx, "Input.dispatchKeyEvent", map[string]any{
			"type": typ,
			"key":  key,
			"code": code,
		}, nil); err != nil {
			return err
		}
	}
	return nil
}

// Close shuts down the WebSocket connection, kills any spawned Chrome instance, and removes temp dirs.
func (c *CDPClient) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	var err error
	if c.conn != nil {
		err = c.conn.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
	if c.tempDir != "" {
		_ = os.RemoveAll(c.tempDir)
	}
	return err
}

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/alexandrmotologa/agenteye/pkg/audit"
	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/healer"
	"github.com/alexandrmotologa/agenteye/pkg/synthesizer"
	"github.com/alexandrmotologa/agenteye/pkg/telemetry"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ServeStdio runs a Model Context Protocol (MCP) JSON-RPC 2.0 server over stdin/stdout.
func ServeStdio(ctx context.Context, grounder *vlm.Client, chromeBin string) error {
	return Serve(ctx, os.Stdin, os.Stdout, grounder, chromeBin)
}

// Serve handles MCP JSON-RPC messages from in and writes responses to out.
func Serve(ctx context.Context, in io.Reader, out io.Writer, grounder *vlm.Client, chromeBin string) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		// Notifications have no id and expect no reply.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		resp := handleRPC(ctx, req, grounder, chromeBin)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func handleRPC(ctx context.Context, req rpcRequest, grounder *vlm.Client, chromeBin string) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "agenteye",
					"version": "0.1.0",
				},
			},
		}

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolDefinitions(),
			},
		}

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return errResp(req.ID, -32602, "invalid params")
		}
		text, isErr := executeTool(ctx, params.Name, params.Arguments, grounder, chromeBin)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"isError": isErr,
				"content": []map[string]string{
					{"type": "text", "text": text},
				},
			},
		}

	default:
		return errResp(req.ID, -32601, fmt.Sprintf("method %q not found", req.Method))
	}
}

func executeTool(ctx context.Context, name string, args map[string]any, grounder *vlm.Client, chromeBin string) (string, bool) {
	strArg := func(k string) string {
		if v, ok := args[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}

	switch name {
	case "agenteye_audit":
		url := strArg("url")
		if url == "" {
			return "missing required argument: url", true
		}
		ctrl, err := browser.Launch(ctx, browser.LaunchOptions{BinaryPath: chromeBin, Headless: true})
		if err != nil {
			return err.Error(), true
		}
		defer ctrl.Close()
		rep, err := audit.AuditViewports(ctx, ctrl, url, nil)
		if err != nil {
			return err.Error(), true
		}
		raw, _ := json.MarshalIndent(rep, "", "  ")
		return string(raw), false

	case "agenteye_synthesize":
		url := strArg("url")
		story := strArg("story")
		if url == "" || story == "" {
			return "missing required arguments: url and story", true
		}
		ctrl, err := browser.Launch(ctx, browser.LaunchOptions{BinaryPath: chromeBin, Headless: true})
		if err != nil {
			return err.Error(), true
		}
		defer ctrl.Close()
		res, err := synthesizer.Synthesize(ctx, ctrl, grounder, url, story, "", strArg("pom"), nil)
		if err != nil {
			return err.Error(), true
		}
		return res.SpecCode, false

	case "agenteye_heal":
		dir := strArg("suite_dir")
		if dir == "" {
			return "missing required argument: suite_dir", true
		}
		rep, err := healer.HealSuite(ctx, grounder, browser.LaunchOptions{BinaryPath: chromeBin, Headless: true}, healer.RunOptions{
			SuiteDir: dir,
			SuiteArg: strArg("suite"),
			Heal:     true,
		})
		if err != nil {
			return err.Error(), true
		}
		raw, _ := json.MarshalIndent(rep, "", "  ")
		return string(raw), false

	case "agenteye_snapshot_dom":
		url := strArg("url")
		if url == "" {
			return "missing required argument: url", true
		}
		ctrl, err := browser.Launch(ctx, browser.LaunchOptions{BinaryPath: chromeBin, Headless: true})
		if err != nil {
			return err.Error(), true
		}
		defer ctrl.Close()
		if err := ctrl.Navigate(ctx, url); err != nil {
			return err.Error(), true
		}
		snap, err := ctrl.Snapshot(ctx)
		if err != nil {
			return err.Error(), true
		}
		raw, _ := json.MarshalIndent(map[string]any{
			"url":            snap.URL,
			"title":          snap.Title,
			"capture_ms":     snap.CaptureTime.Milliseconds(),
			"elements":       snap.Elements,
			"runtime_issues": snap.RuntimeIssues,
			"rss":            telemetry.Sample(telemetry.DefaultCeilingMB),
		}, "", "  ")
		return string(raw), false

	default:
		return fmt.Sprintf("unknown tool %q", name), true
	}
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "agenteye_audit",
			"description": "Audit a web page across mobile, desktop, and wide viewports for text wrapping, overlapping elements, WCAG contrast, overflow, and console/network errors.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]string{"type": "string", "description": "Target HTTP/HTTPS URL"},
				},
				"required": []string{"url"},
			},
		},
		{
			"name":        "agenteye_synthesize",
			"description": "Execute a natural language user story in headless Chrome and synthesize a TypeScript Playwright test.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":   map[string]string{"type": "string"},
					"story": map[string]string{"type": "string"},
					"pom":   map[string]string{"type": "string", "description": "Optional Page Object class name"},
				},
				"required": []string{"url", "story"},
			},
		},
		{
			"name":        "agenteye_heal",
			"description": "Run a Playwright test suite, visually relocate failing locators via CDP, patch TypeScript test files, and verify green.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"suite_dir": map[string]string{"type": "string"},
					"suite":     map[string]string{"type": "string"},
				},
				"required": []string{"suite_dir"},
			},
		},
		{
			"name":        "agenteye_snapshot_dom",
			"description": "Open a URL in headless Chrome and return extracted DOM/ARIA elements, runtime console/network issues, and RSS memory metrics.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]string{"type": "string"},
				},
				"required": []string{"url"},
			},
		},
	}
}

func errResp(id json.RawMessage, code int, msg string) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg},
	}
}

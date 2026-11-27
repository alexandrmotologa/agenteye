package cockpit

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/audit"
	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/healer"
	"github.com/alexandrmotologa/agenteye/pkg/synthesizer"
	"github.com/alexandrmotologa/agenteye/pkg/telemetry"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
	"github.com/alexandrmotologa/agenteye/pkg/ws"
)

//go:embed web/*
var webAssets embed.FS

// LogEntry represents one timestamped telemetry or agent event shown in the Cockpit log stream.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

// OverlayBox carries a bounding box and ranked locator metadata for canvas inspection.
type OverlayBox struct {
	Index       int     `json:"index"`
	Tag         string  `json:"tag"`
	Role        string  `json:"role"`
	Label       string  `json:"label"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Width       float64 `json:"width"`
	Height      float64 `json:"height"`
	Interactive bool    `json:"interactive"`
	Locator     string  `json:"locator"`
	Strategy    string  `json:"strategy"`
	Resilience  float64 `json:"resilience"`
	LineHeight  float64 `json:"line_height"`
}

// CockpitState holds the latest synchronized state pushed to connecting WebSocket clients.
type CockpitState struct {
	URL         string                     `json:"url"`
	Title       string                     `json:"title"`
	Viewport    browser.Viewport           `json:"viewport"`
	CaptureMs   int64                      `json:"capture_ms"`
	FrameB64    string                     `json:"frame_b64,omitempty"`
	FrameFormat string                     `json:"frame_format,omitempty"`
	Boxes       []OverlayBox               `json:"boxes"`
	Highlight   *browser.Rect              `json:"highlight,omitempty"`
	Defects     []audit.VisualDefect       `json:"defects"`
	Steps       []synthesizer.RecordedStep `json:"steps"`
	SpecCode    string                     `json:"spec_code,omitempty"`
	History     []healer.HealingEvent      `json:"history"`
	Logs        []LogEntry                 `json:"logs"`
	Telemetry   telemetry.Snapshot         `json:"telemetry"`
}

// Server serves the embedded Web Cockpit on port 8484 and coordinates live browser streaming.
type Server struct {
	addr        string
	ctrl        browser.Controller
	grounder    *vlm.Client
	memoryStore *healer.MemoryStore
	artifactDir string

	mu      sync.RWMutex
	state   CockpitState
	clients map[*ws.Conn]struct{}
	srv     *http.Server
	ctrlMu  sync.Mutex
}

// Options configures the Cockpit HTTP + WebSocket server.
type Options struct {
	Port        int
	Controller  browser.Controller
	Grounder    *vlm.Client
	MemoryPath  string
	ArtifactDir string
}

// NewServer initializes a Cockpit server instance.
func NewServer(opts Options) (*Server, error) {
	if opts.Port <= 0 {
		opts.Port = 8484
	}
	if opts.ArtifactDir == "" {
		opts.ArtifactDir = filepath.Join(".agenteye", "artifacts")
	}
	mem, err := healer.OpenMemoryStore(opts.MemoryPath)
	if err != nil {
		return nil, err
	}
	if opts.Grounder == nil {
		opts.Grounder = vlm.NewClient(vlm.Config{Provider: vlm.ProviderAuto, UseSoM: true})
	}

	s := &Server{
		addr:        fmt.Sprintf("127.0.0.1:%d", opts.Port),
		ctrl:        opts.Controller,
		grounder:    opts.Grounder,
		memoryStore: mem,
		artifactDir: opts.ArtifactDir,
		clients:     make(map[*ws.Conn]struct{}),
		state: CockpitState{
			Viewport:  browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1},
			History:   mem.List(),
			Telemetry: telemetry.Sample(telemetry.DefaultCeilingMB),
			Logs: []LogEntry{{
				Time:    time.Now().UTC().Format("15:04:05"),
				Level:   "info",
				Source:  "cockpit",
				Message: "Cockpit initialized; waiting for browser stream or action",
			}},
		},
	}
	return s, nil
}

// Start binds the HTTP listener and begins serving in the background.
func (s *Server) Start(ctx context.Context) (string, error) {
	mux := http.NewServeMux()
	webFS, err := fs.Sub(webAssets, "web")
	if err != nil {
		return "", err
	}
	mux.Handle("/", http.FileServer(http.FS(webFS)))
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/navigate", s.handleNavigate)
	mux.HandleFunc("/api/viewport", s.handleViewport)
	mux.HandleFunc("/api/audit", s.handleAudit)
	mux.HandleFunc("/api/synthesize", s.handleSynthesize)
	mux.HandleFunc("/api/heal", s.handleHeal)
	mux.HandleFunc("/api/interact", s.handleInteract)
	mux.HandleFunc("/api/artifacts/", s.handleArtifact)

	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return "", fmt.Errorf("listen %s: %w", s.addr, err)
	}
	s.addr = ln.Addr().String()
	s.srv = &http.Server{Handler: mux}

	go func() {
		_ = s.srv.Serve(ln)
	}()

	// Periodic RSS telemetry ticker
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap := telemetry.Sample(telemetry.DefaultCeilingMB)
				s.mu.Lock()
				s.state.Telemetry = snap
				s.mu.Unlock()
				s.broadcast(map[string]any{"type": "telemetry", "telemetry": snap})
			}
		}
	}()

	// If a live CDPClient is attached, start screencast frames into the Cockpit canvas.
	if cdp, ok := s.ctrl.(*browser.CDPClient); ok {
		_ = cdp.StartScreencast(ctx, 1280, 800, 68, func(jpegBytes []byte) {
			s.PublishFrame(jpegBytes, "jpeg")
		})
	}

	return "http://" + s.addr, nil
}

// Close stops the HTTP server and closes all WebSocket clients.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	for c := range s.clients {
		_ = c.Close()
		delete(s.clients, c)
	}
	s.mu.Unlock()
	if s.srv != nil {
		return s.srv.Shutdown(ctx)
	}
	return nil
}

// AttachController binds or replaces the active browser controller.
func (s *Server) AttachController(ctrl browser.Controller) {
	s.ctrlMu.Lock()
	s.ctrl = ctrl
	s.ctrlMu.Unlock()
}

// PublishFrame broadcasts a raw JPEG/PNG frame to connected Cockpit browsers.
func (s *Server) PublishFrame(imgBytes []byte, format string) {
	if len(imgBytes) == 0 {
		return
	}
	b64 := base64.StdEncoding.EncodeToString(imgBytes)
	s.mu.Lock()
	s.state.FrameB64 = b64
	s.state.FrameFormat = format
	s.state.Telemetry = telemetry.Sample(telemetry.DefaultCeilingMB)
	s.mu.Unlock()

	s.broadcast(map[string]any{
		"type":      "frame",
		"format":    format,
		"frame_b64": b64,
	})
}

// PublishSnapshot updates frame, DOM overlay boxes, and visual defect list from a PageSnapshot.
func (s *Server) PublishSnapshot(snap *browser.PageSnapshot, highlight *browser.Rect) {
	if snap == nil {
		return
	}
	boxes := make([]OverlayBox, 0, len(snap.Elements))
	for _, el := range snap.Elements {
		if !el.Visible || el.Box.Area() <= 0 {
			continue
		}
		ranked := synthesizer.BestLocator(el, snap.Elements)
		lbl := el.Name
		if lbl == "" {
			lbl = el.Text
		}
		boxes = append(boxes, OverlayBox{
			Index:       el.Index,
			Tag:         el.Tag,
			Role:        el.Role,
			Label:       lbl,
			X:           el.Box.X,
			Y:           el.Box.Y,
			Width:       el.Box.Width,
			Height:      el.Box.Height,
			Interactive: el.Interactive,
			Locator:     ranked.Expression,
			Strategy:    string(ranked.Strategy),
			Resilience:  ranked.Resilience,
			LineHeight:  el.LineHeight,
		})
	}

	auditRep := audit.AuditSnapshot(snap)
	b64 := base64.StdEncoding.EncodeToString(snap.Screenshot)
	fmtName := snap.Format
	if fmtName == "" {
		fmtName = "png"
	}

	s.mu.Lock()
	s.state.URL = snap.URL
	s.state.Title = snap.Title
	s.state.Viewport = snap.Viewport
	s.state.CaptureMs = snap.CaptureTime.Milliseconds()
	s.state.FrameB64 = b64
	s.state.FrameFormat = fmtName
	s.state.Boxes = boxes
	s.state.Highlight = highlight
	s.state.Defects = auditRep.Defects
	s.state.Telemetry = telemetry.Sample(telemetry.DefaultCeilingMB)
	s.mu.Unlock()

	s.broadcast(map[string]any{
		"type":       "snapshot",
		"url":        snap.URL,
		"title":      snap.Title,
		"viewport":   snap.Viewport,
		"capture_ms": snap.CaptureTime.Milliseconds(),
		"format":     fmtName,
		"frame_b64":  b64,
		"boxes":      boxes,
		"highlight":  highlight,
		"defects":    auditRep.Defects,
	})
}

// PublishLog appends a log line and streams it to all connected Cockpit tabs.
func (s *Server) PublishLog(level, source, msg string) {
	entry := LogEntry{
		Time:    time.Now().UTC().Format("15:04:05"),
		Level:   level,
		Source:  source,
		Message: msg,
	}
	s.mu.Lock()
	s.state.Logs = append(s.state.Logs, entry)
	if len(s.state.Logs) > 200 {
		s.state.Logs = s.state.Logs[len(s.state.Logs)-200:]
	}
	s.mu.Unlock()
	s.broadcast(map[string]any{"type": "log", "entry": entry})
}

// PublishSynthesis updates recorded steps and generated TypeScript code in the Cockpit.
func (s *Server) PublishSynthesis(res *synthesizer.SynthesisResult) {
	if res == nil {
		return
	}
	s.mu.Lock()
	s.state.Steps = res.Steps
	s.state.SpecCode = res.SpecCode
	s.mu.Unlock()
	s.broadcast(map[string]any{
		"type":      "synthesis",
		"steps":     res.Steps,
		"spec_code": res.SpecCode,
	})
}

// PublishHealing records and streams a healing event to the Self-Healing Diff Studio.
func (s *Server) PublishHealing(ev healer.HealingEvent) {
	if s.memoryStore != nil {
		_ = s.memoryStore.Append(ev)
	}
	s.mu.Lock()
	if s.memoryStore != nil {
		s.state.History = s.memoryStore.List()
	} else {
		s.state.History = append([]healer.HealingEvent{ev}, s.state.History...)
	}
	s.mu.Unlock()
	s.broadcast(map[string]any{"type": "healing", "event": ev, "history": s.state.History})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.clients[conn] = struct{}{}
	snapshotCopy := s.state
	s.mu.Unlock()

	if payload, err := json.Marshal(map[string]any{"type": "init", "state": snapshotCopy}); err == nil {
		_ = conn.WriteText(payload)
	}

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.clients, conn)
			s.mu.Unlock()
			_ = conn.Close()
		}()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

func (s *Server) broadcast(msg any) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	s.mu.RLock()
	conns := make([]*ws.Conn, 0, len(s.clients))
	for c := range s.clients {
		conns = append(conns, c)
	}
	s.mu.RUnlock()

	for _, c := range conns {
		if err := c.WriteText(raw); err != nil {
			s.mu.Lock()
			delete(s.clients, c)
			s.mu.Unlock()
			_ = c.Close()
		}
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	st := s.state
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleNavigate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.URL) == "" {
		http.Error(w, "invalid url", http.StatusBadRequest)
		return
	}

	ctrl, err := s.ensureController(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.PublishLog("info", "browser", "Navigating to "+req.URL)
	if err := ctrl.Navigate(r.Context(), req.URL); err != nil {
		s.PublishLog("error", "browser", err.Error())
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	snap, err := ctrl.Snapshot(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.PublishSnapshot(snap, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": snap.URL, "elements": len(snap.Elements)})
}

func (s *Server) handleViewport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var vp browser.Viewport
	if err := json.NewDecoder(r.Body).Decode(&vp); err != nil || vp.Width <= 0 || vp.Height <= 0 {
		http.Error(w, "invalid viewport", http.StatusBadRequest)
		return
	}
	ctrl, err := s.ensureController(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := ctrl.SetViewport(r.Context(), vp); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	snap, err := ctrl.Snapshot(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.PublishSnapshot(snap, nil)
	s.PublishLog("info", "viewport", fmt.Sprintf("Switched viewport to %dx%d", vp.Width, vp.Height))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "viewport": vp})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	ctrl, err := s.ensureController(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if strings.TrimSpace(req.URL) != "" {
		if err := ctrl.Navigate(r.Context(), req.URL); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	snap, err := ctrl.Snapshot(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.PublishSnapshot(snap, nil)
	rep := audit.AuditSnapshot(snap)
	s.PublishLog("info", "audit", fmt.Sprintf("Audited %s (%dx%d): %d defect(s)", snap.URL, snap.Viewport.Width, snap.Viewport.Height, len(rep.Defects)))
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleSynthesize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		URL      string `json:"url"`
		Story    string `json:"story"`
		POMClass string `json:"pom_class"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.URL) == "" || strings.TrimSpace(req.Story) == "" {
		http.Error(w, "url and story are required", http.StatusBadRequest)
		return
	}

	ctrl, err := s.ensureController(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.PublishLog("info", "synthesizer", "Synthesizing story: "+req.Story)
	res, err := synthesizer.Synthesize(r.Context(), ctrl, s.grounder, req.URL, req.Story, "", req.POMClass,
		func(step synthesizer.RecordedStep, snap *browser.PageSnapshot, grounded *vlm.GroundedAction) {
			var hi *browser.Rect
			if grounded != nil && grounded.Target != nil {
				box := grounded.Target.Box
				hi = &box
			}
			s.PublishSnapshot(snap, hi)
			s.PublishLog("info", "synthesizer", fmt.Sprintf("Step %d [%s] -> %s (R=%.2f)", step.Order, step.Action, step.Locator.Expression, step.Locator.Resilience))
		},
	)
	if err != nil {
		s.PublishLog("error", "synthesizer", err.Error())
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.PublishSynthesis(res)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleHeal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		SuiteDir string `json:"suite_dir"`
		SuiteArg string `json:"suite_arg"`
		GitHubPR bool   `json:"github_pr"`
		RepoSlug string `json:"repo_slug"`
		DryRunPR bool   `json:"dry_run_pr"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.SuiteDir) == "" {
		http.Error(w, "suite_dir is required", http.StatusBadRequest)
		return
	}

	s.PublishLog("info", "healer", "Running Playwright suite in "+req.SuiteDir)
	report, err := healer.HealSuite(r.Context(), s.grounder, browser.LaunchOptions{
		Headless: true,
		Viewport: browser.Viewport{Name: "desktop", Width: 1440, Height: 900, Scale: 1},
	}, healer.RunOptions{
		SuiteDir:    req.SuiteDir,
		SuiteArg:    req.SuiteArg,
		Heal:        true,
		GitHubPR:    req.GitHubPR,
		RepoSlug:    req.RepoSlug,
		DryRunPR:    req.DryRunPR,
		ArtifactDir: s.artifactDir,
		Observer: func(ev healer.HealingEvent) {
			s.PublishHealing(ev)
			s.PublishLog("info", "healer", fmt.Sprintf("Healed %s:%d -> %s", filepath.Base(ev.TestFile), ev.Line, ev.NewLocator))
		},
	})
	if err != nil {
		s.PublishLog("error", "healer", err.Error())
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleInteract(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Action string  `json:"action"` // click | type | press
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Text   string  `json:"text"`
		Key    string  `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	ctrl, err := s.ensureController(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	switch req.Action {
	case "click":
		if err := ctrl.Click(r.Context(), req.X, req.Y); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.PublishLog("info", "remote", fmt.Sprintf("Remote click at (%.0f, %.0f)", req.X, req.Y))
	case "type":
		if err := ctrl.TypeText(r.Context(), req.Text); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.PublishLog("info", "remote", fmt.Sprintf("Remote typed %d char(s)", len(req.Text)))
	case "press":
		if err := ctrl.PressKey(r.Context(), req.Key); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.PublishLog("info", "remote", "Remote pressed "+req.Key)
	default:
		http.Error(w, "unsupported action", http.StatusBadRequest)
		return
	}

	snap, err := ctrl.Snapshot(r.Context())
	if err == nil {
		s.PublishSnapshot(snap, nil)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleArtifact(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/artifacts/")
	rel = filepath.Clean(rel)
	if rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	absBase, _ := filepath.Abs(s.artifactDir)
	absTarget, _ := filepath.Abs(filepath.Join(s.artifactDir, rel))
	if !strings.HasPrefix(absTarget, absBase) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if _, err := os.Stat(absTarget); err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, absTarget)
}

func (s *Server) ensureController(ctx context.Context) (browser.Controller, error) {
	s.ctrlMu.Lock()
	defer s.ctrlMu.Unlock()
	if s.ctrl != nil {
		return s.ctrl, nil
	}
	ctrl, err := browser.Launch(ctx, browser.LaunchOptions{
		Headless: true,
		Viewport: s.state.Viewport,
	})
	if err != nil {
		return nil, err
	}
	s.ctrl = ctrl
	_ = ctrl.StartScreencast(context.Background(), 1280, 800, 68, func(jpegBytes []byte) {
		s.PublishFrame(jpegBytes, "jpeg")
	})
	return s.ctrl, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

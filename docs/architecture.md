# Architecture and Algorithms

`agenteye` is a single Go binary that drives Chromium over Chrome DevTools Protocol (CDP), grounds natural language instructions against rendered viewports, emits TypeScript Playwright tests, checks layout and runtime health across viewports, and repairs broken selectors when UI code changes.

## Subsystems

### 1. RFC 6455 WebSocket and CDP Driver (`pkg/ws`, `pkg/browser`)

`pkg/ws` implements RFC 6455 client and server framing using the Go standard library (`net`, `crypto/sha1`, `bufio`, `net/http` hijacking). Both the headless Chrome CDP client and the Cockpit WebSocket stream share this implementation without external dependencies.

`pkg/browser` discovers Chrome, Chromium, Microsoft Edge, or Playwright headless shells across Windows, macOS, and Linux, starts the browser with `--headless=new --remote-debugging-port=0`, and provides:
- Viewport screenshots via `Page.captureScreenshot` (PNG or JPEG) and live frames via `Page.startScreencast`.
- Single-roundtrip `Runtime.evaluate` DOM extraction capturing bounding rectangles, ARIA roles, accessible names, labels, placeholders, `data-testid` attributes, computed `lineHeight`, `fontSize`, vertical padding, colors, scroll/client dimensions, CSS selectors, and XPaths.
- Runtime telemetry hooks over `Log.entryAdded`, `Runtime.exceptionThrown`, and `Network.responseReceived` (`status >= 400`).
- Playwright-compatible `storageState.json` injection (`Network.setCookies` and `Page.addScriptToEvaluateOnNewDocument` for `localStorage`).
- Interactive watch bindings (`Runtime.addBinding` for `__agenteyeRecord`) and cubic Bezier pointer trajectories.

### 2. Multimodal Grounding, SoM, and Privacy Scrubbing (`pkg/vlm`)

When a Vision-Language Model (`ollama`, `anthropic`, or `openai`) is configured, `agenteye` renders numbered Set-of-Mark (SoM) bounding boxes directly onto the viewport screenshot (`som_overlay.go`) using an embedded 5x7 bitmap font. Before sending data to external cloud APIs (`anthropic`, `openai`), `ScrubSnapshotForCloudVLM` redacts password/token/card inputs in both DOM fields and rendered image regions.

Predicted bounding boxes $\hat{B}$ are converted from normalized `[0, 1]` or `[0, 1000]` coordinates into CSS pixels and matched against visible DOM element boxes $\mathcal{B}_{\text{DOM}}$ by maximizing Generalized Intersection over Union:

$$\text{GIoU}(B_1, B_2) = \frac{|B_1 \cap B_2|}{|B_1 \cup B_2|} - \frac{|C \setminus (B_1 \cup B_2)|}{|C|}$$

where $C$ is the smallest axis-aligned rectangle enclosing both $B_1$ and $B_2$.

In `heuristic` mode (or when `auto` detects no model API key), `GroundHeuristic` ranks visible elements using role compatibility, quoted value extraction, and weighted token matching across `data-testid`, `aria-label`, `placeholder`, accessible name, `id`, and visible text.

### 3. Locator Resilience Ranking, Adaptive Stepping, and Watch Mode (`pkg/synthesizer`)

Each grounded target element is evaluated across up to seven Playwright locator strategies: `Role`, `TestId`, `Label`, `Placeholder`, `Text`, `CSS`, and `XPath`. Candidates are scored by:

$$R(L) = 0.45 \cdot \text{Uniqueness}(L) + 0.45 \cdot \text{SemanticPurity}(L) - 0.10 \cdot \text{Depth}(L)$$

`PlanStory` splits compound user stories into atomic steps (`click`, `fill`, `select`, `press`, `hover`, `assert_text`, `assert_url`), executes every step against live Chrome, and writes `@playwright/test` TypeScript specs (with optional Page Object Model classes via `--pom`). With `--adaptive`, `SynthesizeAdaptive` queries the VLM step-by-step on each updated screen. `WatchRecorder` translates live user actions from `agenteye watch` into ranked Playwright code.

### 4. Visual Audit, WCAG Contrast, GIF Diff, and Export (`pkg/audit`)

`AuditSnapshot` checks every viewport against layout, accessibility, and runtime invariants:
- Text wrapping on single-line actionable controls (`(height - paddingV) > 1.4 * lineHeight + 2`).
- Pairwise overlap among distinct non-ancestor interactive elements (`intersection / minArea > 0.05`).
- Text truncation inside fixed-width overflow-hidden controls (`scrollWidth > clientWidth`).
- Horizontal document or element overflow beyond `viewportWidth`.
- Zero-area visible interactive controls (`width < 2 || height < 2`).
- WCAG 2.1 contrast ratio on opaque foreground/background CSS pairs (`>= 4.5:1` standard text, `>= 3.0:1` large text `>= 24px`).
- Console errors, uncaught JavaScript exceptions, and failed HTTP responses (`status >= 400`).

`CompareImages` computes pixel Mean Absolute Error (MAE), 16x16 block Structural Similarity (SSIM), connected changed-region bounding boxes, and an annotated magenta PNG diff image using compact `uint8` luma buffers. `BuildBeforeAfterGIF` encodes before/after captures into an animated `GIF89a` in pure Go. `RenderSARIF` and `RenderHTMLReport` export audit results for CI and review.

### 5. Self-Healing Loop, Strict/Stability Patching, and GitHub PRs (`pkg/healer`)

When `agenteye run --heal` intercepts a Playwright failure (`TimeoutError`, `strict mode violation`, `not stable`, `intercepts pointer events`), it:
1. Parses the failing file path, line number, and broken locator from Playwright's JSON or CLI output.
2. Navigates headless Chrome to the spec's `page.goto` target and replays preceding steps up to the failing line.
3. Applies either strict-mode disambiguation (`PatchStrictModeInSource`), stability guard injection (`PatchStabilityWaitInSource`), or visual relocation + `PatchLocatorInFile`.
4. Re-runs `npx playwright test` to confirm the suite passes, writes `before.png`, `after.png`, `diff.png`, and `diff.gif` plus metadata to `.agenteye/memory.json`, and optionally commits and opens a Pull Request via `CreateHealingPR`.

### 6. Embedded Cockpit, MCP Server, and Mutation Benchmark (`pkg/cockpit`, `pkg/mcp`, `pkg/bench`)

- `pkg/cockpit` embeds static HTML, CSS, and JavaScript via `//go:embed web/*`, serving live canvas streaming, remote click/type browser control (`/api/interact`), bounding-box inspection, defect tables, and the Self-Healing Diff Studio (with GIF playback) on port `8484`.
- `pkg/mcp` implements a JSON-RPC 2.0 Model Context Protocol server over `stdin`/`stdout`.
- `pkg/bench` validates end-to-end self-healing recovery rate, latency, and `< 25 MB` RSS compliance against synthetic UI mutations in real Chrome and Playwright.

# Architecture and Algorithms

`agenteye` is a single Go binary that drives Chromium over Chrome DevTools Protocol (CDP), grounds natural language instructions against rendered viewports, emits TypeScript Playwright tests, checks layout geometry across viewports, and repairs broken selectors when UI code changes.

## Subsystems

### 1. RFC 6455 WebSocket and CDP Driver (`pkg/ws`, `pkg/browser`)

`pkg/ws` implements RFC 6455 client and server framing using the Go standard library (`net`, `crypto/sha1`, `bufio`, `net/http` hijacking). Both the headless Chrome CDP client and the Cockpit WebSocket stream share this implementation without external dependencies.

`pkg/browser` discovers Chrome, Chromium, Microsoft Edge, or Playwright headless shells across Windows, macOS, and Linux, starts the browser with `--headless=new --remote-debugging-port=0`, and extracts:
- Viewport screenshots via `Page.captureScreenshot` (PNG or JPEG) and live frames via `Page.startScreencast`.
- Interactive and semantic DOM elements via a single `Runtime.evaluate` pass, capturing bounding rectangles, ARIA roles, accessible names, labels, placeholders, `data-testid` attributes, computed `lineHeight`, `fontSize`, scroll/client dimensions, CSS selectors, and XPaths.
- Pointer trajectories using cubic Bezier interpolation before mouse click events.

### 2. Multimodal Grounding and GIoU Alignment (`pkg/vlm`)

When a Vision-Language Model (`ollama`, `anthropic`, or `openai`) is configured, `agenteye` renders numbered Set-of-Mark (SoM) bounding boxes directly onto the viewport screenshot (`som_overlay.go`) using an embedded 5x7 bitmap font.

Predicted bounding boxes $\hat{B}$ are converted from normalized `[0, 1]` or `[0, 1000]` coordinates into CSS pixels and matched against visible DOM element boxes $\mathcal{B}_{\text{DOM}}$ by maximizing Generalized Intersection over Union:

$$\text{GIoU}(B_1, B_2) = \frac{|B_1 \cap B_2|}{|B_1 \cup B_2|} - \frac{|C \setminus (B_1 \cup B_2)|}{|C|}$$

where $C$ is the smallest axis-aligned rectangle enclosing both $B_1$ and $B_2$.

In `heuristic` mode (or when `auto` detects no model API key), `GroundHeuristic` ranks visible elements using role compatibility, quoted value extraction, and weighted token matching across `data-testid`, `aria-label`, `placeholder`, accessible name, `id`, and visible text.

### 3. Locator Resilience Ranking and Code Generation (`pkg/synthesizer`)

Each grounded target element is evaluated across up to seven Playwright locator strategies: `Role`, `TestId`, `Label`, `Placeholder`, `Text`, `CSS`, and `XPath`. Candidates are scored by:

$$R(L) = 0.45 \cdot \text{Uniqueness}(L) + 0.45 \cdot \text{SemanticPurity}(L) - 0.10 \cdot \text{Depth}(L)$$

`PlanStory` splits compound user stories into atomic steps (`click`, `fill`, `select`, `press`, `hover`, `assert_text`, `assert_url`), executes every step against live Chrome to verify state transitions, and writes `@playwright/test` TypeScript specs (with optional Page Object Model classes via `--pom`).

### 4. Visual Layout Audit and Perceptual Diffing (`pkg/audit`)

`AuditSnapshot` checks every viewport against five layout invariants:
- Text wrapping on single-line actionable controls (`height > 1.4 * lineHeight + paddingAllowance`).
- Pairwise overlap among distinct non-ancestor interactive elements (`intersection / minArea > 0.05`).
- Text truncation inside fixed-width overflow-hidden controls (`scrollWidth > clientWidth`).
- Horizontal document or element overflow beyond `viewportWidth`.
- Zero-area visible interactive controls (`width < 2 || height < 2`).

`CompareImages` computes pixel Mean Absolute Error (MAE), 16x16 block Structural Similarity (SSIM), connected changed-region bounding boxes, and an annotated magenta PNG diff image.

### 5. Self-Healing Loop and GitHub PR Automation (`pkg/healer`)

When `agenteye run --heal` intercepts a Playwright failure (`TimeoutError`, `waiting for ...`), it:
1. Parses the failing `.spec.ts` file path, line number, and broken locator from Playwright's JSON or CLI output.
2. Navigates headless Chrome to the spec's `page.goto` target and replays preceding steps up to the failing line.
3. Captures a failure screenshot, relocates the moved or renamed element with `vlm.Client.RelocateElement`, and computes the highest-scoring Playwright locator.
4. Rewrites only the broken locator call via `PatchLocatorInFile` (a quote-aware, comment-aware TypeScript scanner preserving chained calls and indentation) and generates a unified diff.
5. Re-runs `npx playwright test` to confirm the suite passes, writes screenshots and metadata to `.agenteye/memory.json`, and optionally commits and opens a Pull Request via `CreateHealingPR`.

### 6. Embedded Cockpit (`pkg/cockpit`)

`pkg/cockpit` embeds static HTML, CSS, and JavaScript via `//go:embed web/*`, serving a live canvas stream, interactive bounding-box inspection, defect tables, and the Self-Healing Diff Studio on port `8484`.

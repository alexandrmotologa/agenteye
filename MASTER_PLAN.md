# agenteye: Architecture and Engineering Master Plan
Autonomous Multimodal Vision Agent for End-to-End Test Synthesis, Visual Regression & Self-Healing Playwright CI/CD
Target: High-Performance Go Daemon & Multimodal Agent (< 25MB RAM) with Embedded Visual Test Cockpit

---

## 1. Problem Statement and Scope

### 1.1 The Fragility and Maintenance Crisis of UI Test Suites
End-to-end (E2E) browser automation test suites (Playwright, Cypress, Selenium) represent a critical quality gate for enterprise web applications. However, automated testing suffers from severe systemic operational friction:
1. **High Authoring Latency**: Writing and maintaining Playwright scripts manually requires software engineers to inspect DOM trees, craft fragile CSS/XPath selectors, and orchestrate complex wait conditions.
2. **Brittle Selectors & Flakiness**: A minor CSS redesign, DOM hierarchy restructuring, or frontend framework upgrade immediately breaks dozens of test locators, even when user-facing functionality remains 100% operational.
3. **Silent Visual Regressions**: Traditional code-level assertions verify DOM element existence, but completely miss critical visual bugs such as text wrapping onto multiple lines, overlapping buttons, layout crowding, or unstyled modal popups.
4. **Maintenance Burnout**: Engineering teams spend up to 40% of their sprint time diagnosing false-positive CI test failures and updating selectors rather than shipping product features.

### 1.2 The agenteye Solution
`agenteye` is an autonomous multimodal vision-language agent and self-healing test automation engine written in Go:
- **Natural Language to Playwright Synthesis**: Ingests plain-text user stories (e.g., *"Sign up, navigate to billing, select Enterprise plan, and verify invoice preview"*), drives a headless browser, visually inspects the screen via Vision-Language Models (Qwen2.5-VL, Claude 3.5 Sonnet, GPT-4o), and automatically writes robust TypeScript Playwright test suites.
- **Autonomous Visual Flakiness & Defect Detection**: Captures viewport screenshots at 60fps, mathematically detecting text-wrapping bugs, button truncation, element overlaps, and responsive viewport clipping before deployment.
- **Closed-Loop Self-Healing Engine**: When a Playwright test fails in CI/CD, `agenteye` traps the failure, captures the DOM tree and screenshot, visually re-locates the moved or restyled element, patches the broken selector in the test codebase, re-runs the test to verify green, and commits the fix.
- **Automated GitHub PR Generator**: Creates an isolated Git branch, commits the healed test script, and automatically opens a GitHub Pull Request complete with before/after visual diffs and green test logs.
- **Embedded Web Cockpit**: A visual dashboard on port 8484 featuring live browser canvas streaming, interactive bounding-box overlays, and self-healing history logs.

---

## 2. System Architecture

```
+-------------------------------------------------------------+
|                      User Intent / CI/CD                    |
|       ("Test checkout with coupon SAVE20" / GitHub Actions) |
+-------------------------------------------------------------+
                               |
                               v
+-------------------------------------------------------------+
|                      agenteye Core                          |
|                                                             |
|  +---------------------+        +------------------------+  |
|  | Browser Controller  |------->| Multi-Viewport Canvas  |  |
|  | (Chrome CDP / Go)   |        | (Desktop, Tablet, Mob) |  |
|  +---------------------+        +------------------------+  |
|            |                                 |              |
|            v                                 v              |
|  +-------------------------------------------------------+  |
|  |           Multimodal VLM Perception Engine            |  |
|  |  - Spatial Bounding-Box Regression (x0, y0, x1, y1)   |  |
|  |  - Semantic Element Identification & Action Intent    |  |
|  |  - Accessibility Tree & Text Anchor Correlation       |  |
|  +-------------------------------------------------------+  |
|                              |                              |
|                              v                              |
|  +-------------------------------------------------------+  |
|  |          Resilient Playwright Code Synthesizer        |  |
|  |  - Generates TypeScript Playwright Test Scripts       |  |
|  |  - Multi-Strategy Locators (Role + Text + Visual Box) |  |
|  |  - Automatic Retry & Fluid Wait Orchestration         |  |
|  +-------------------------------------------------------+  |
|                              |                              |
|                Test Execution & CI Monitoring               |
|                              v                              |
|  +-------------------------------------------------------+  |
|  |             Autonomous Self-Healing Loop              |  |
|  |  - Failure Interceptor: Traps Timeout / Missing Elem  |  |
|  |  - Visual Relocation: Identifies Moved / Styled Node  |  |
|  |  - AST Code Patcher: Rewrites Locator in-place        |  |
|  |  - Verification: Re-runs Test Suite to Green          |  |
|  +-------------------------------------------------------+  |
+------------------------------|------------------------------+
                               |
                               v
+-------------------------------------------------------------+
|                     Outputs & Actions                       |
|  1. Healed Playwright TypeScript Test Suite (.spec.ts)      |
|  2. Automated GitHub PR with Visual Before/After Diff       |
|  3. Embedded Web Cockpit (:8484) Real-Time Video Stream     |
+-------------------------------------------------------------+
```

---

## 3. Mathematical & Algorithmic Formulation

### 3.1 Multimodal Spatial Bounding Box Alignment
Given an input viewport image $I \in \mathbb{R}^{H \times W \times 3}$ and a natural language action descriptor $A$ (e.g., *"Click Checkout Button"*), the VLM emits normalized bounding box coordinates $\hat{B} = (\hat{x}_0, \hat{y}_0, \hat{x}_1, \hat{y}_1)$.

The predicted box is matched against the candidate DOM bounding boxes $\mathcal{B}_{\text{DOM}} = \{B_1, B_2, \dots, B_K\}$ using the Generalized Intersection over Union (GIoU) metric:

$$\text{GIoU}(B_1, B_2) = \frac{|B_1 \cap B_2|}{|B_1 \cup B_2|} - \frac{|C \setminus (B_1 \cup B_2)|}{|C|}$$

Where $C$ is the smallest convex bounding box enclosing both $B_1$ and $B_2$. The candidate maximizing $\text{GIoU}$ is identified as the semantic target.

### 3.2 Locator Resilience Score ($R(L)$)
For candidate locator strategies $L \in \{\text{Role}, \text{Text}, \text{TestId}, \text{CSS}, \text{XPath}\}$, resilience is quantified as:

$$R(L) = w_1 \cdot \text{Uniqueness}(L) + w_2 \cdot \text{SemanticPurity}(L) - w_3 \cdot \text{Depth}(L)$$

Where `getByRole('button', { name: 'Checkout' })` achieves maximum score ($R \approx 0.95$), whereas brittle auto-generated selectors like `div > span:nth-child(3)` are penalized ($R \approx 0.15$).

### 3.3 Visual Layout Defect Audit
`agenteye` audits rendered elements against universal visual layout invariants:
1. **Text Wrapping Invariant**: For actionable elements (buttons, tabs, badges), label height $H(e)$ must equal single-line line-height $h_{\text{line}}(e)$:
   
   $$\text{Defect}_{\text{wrap}}(e) = \mathbf{1}\left(H(e) > 1.4 \cdot h_{\text{line}}(e)\right)$$

2. **Element Overlap**: For any two distinct interactive elements $e_i, e_j$:
   
   $$\text{Overlap}(e_i, e_j) = \frac{|B(e_i) \cap B(e_j)|}{\min(|B(e_i)|, |B(e_j)|)} > 0.05 \implies \text{Defect}_{\text{overlap}}$$

---

## 4. Component Design and Subsystems

### 4.1 Chrome DevTools Protocol (CDP) Controller (`pkg/browser`)
- Pure Go CDP driver with zero external Node.js process dependencies.
- Drives Chrome/Chromium headless instances, capturing high-resolution viewports, DOM trees, and accessibility nodes in $< 15\text{ms}$.
- Emulates realistic human mouse trajectories using cubic Bézier curves and typing cadences.

### 4.2 Multimodal VLM Agent (`pkg/vlm`)
- Interfaces with local VLMs (Qwen2.5-VL via Ollama/vLLM) and cloud models (Claude 3.5 Sonnet, GPT-4o).
- Employs coordinate prompt templates that translate visual bounding boxes directly to page viewport offsets.

### 4.3 Playwright Test Synthesizer (`pkg/synthesizer`)
- Generates clean, idiomatic TypeScript Playwright scripts (`@playwright/test`).
- Enforces best testing practices: Page Object Models (POM), accessibility-first locators, and resilient web-first assertions.

### 4.4 Autonomous Self-Healing Engine (`pkg/healer`)
- Intercepts test failure exceptions (`TimeoutError`, `waiting for locator(...)`).
- Analyzes failure screenshots to identify if the element moved, changed text, or was wrapped in a new container.
- Uses Go AST rewriting to patch test files directly on disk.
- Integrates with GitHub API to create branches, push commits, and open pull requests.

### 4.5 Embedded Web Cockpit (`pkg/cockpit`)
- Serves interactive dashboard on port 8484.
- Features:
  - **Live Browser Stream**: Low-latency WebSocket video canvas showing agent navigation in real time.
  - **Bounding-Box Inspection**: Interactive overlay showing detected UI elements and generated locators.
  - **Self-Healing Diff Studio**: Shows side-by-side screenshots and code diffs for all autonomously fixed tests.

---

## 5. Command-Line Interface (CLI)

```bash
# Autonomously generate a Playwright test from a natural language story
agenteye generate \
  --url "https://app.example.com" \
  --story "Log in as test user, add item to cart, apply promo SAVE20, verify total" \
  --out ./tests/checkout.spec.ts \
  --cockpit

# Run Playwright test suite with autonomous self-healing enabled
agenteye run \
  --suite ./tests/*.spec.ts \
  --heal \
  --github-pr \
  --repo "owner/repo"

# Audit a live web page for visual layout defects and text wrapping
agenteye audit \
  --url "https://app.example.com/dashboard" \
  --viewports "390x844,1440x900,1920x1080" \
  --report ./reports/visual_defects.json

# Launch Cockpit web UI on existing test session
agenteye cockpit --port 8484
```

---

## 6. Directory Structure

```
B:\workgit\agenteye\
├── cmd/
│   └── agenteye/
│       └── main.go                  # CLI entry point and commands
├── pkg/
│   ├── browser/
│   │   ├── cdp.go                   # Chrome DevTools Protocol engine
│   │   ├── screenshot.go            # High-speed viewport capture
│   │   └── dom.go                   # Accessibility and DOM tree extractor
│   ├── vlm/
│   │   ├── client.go                # Multimodal model client (Ollama/Claude/OpenAI)
│   │   ├── prompt.go                # Visual coordinate prompt templates
│   │   └── parser.go                # Bounding-box and action parser
│   ├── synthesizer/
│   │   ├── generator.go             # Playwright TypeScript code generator
│   │   ├── locators.go              # Resilience scoring and selector ranker
│   │   └── templates.go             # Page Object Model templates
│   ├── healer/
│   │   ├── interceptor.go           # CI/CD failure listener
│   │   ├── ast_patcher.go           # TypeScript AST modifier in Go
│   │   └── github.go                # Automated GitHub PR and branch creator
│   ├── audit/
│   │   ├── defects.go               # Text-wrapping and overlap detector
│   │   └── visual_diff.go           # Perceptual screenshot diff engine
│   └── cockpit/
│       ├── server.go                # Embedded HTTP and WebSocket server
│       └── web/
│           ├── index.html           # Real-time visual test studio UI
│           ├── app.js               # Canvas stream & bounding-box renderer
│           └── style.css            # Dark tech clean UI styling
├── test/
│   ├── mock_browser.go              # Mock CDP browser backend
│   └── healer_test.go               # Unit tests for autonomous AST patching
├── go.mod
├── go.sum
├── README.md
└── MASTER_PLAN.md
```

---

## 7. Implementation Roadmap

### Phase 1: Pure Go CDP Browser Controller
- Initialize Go module `github.com/alexandrmotologa/agenteye`.
- Build lightweight Chrome DevTools Protocol driver with screenshot capture.
- Verify sub-15ms frame capture overhead.

### Phase 2: Multimodal VLM Grounding & Action Mapping
- Implement VLM client supporting vision endpoints.
- Build spatial bounding box regression parser.
- Map visual clicks and typing actions to CDP input events.

### Phase 3: Playwright Code Synthesizer
- Build TypeScript code generator emitting idiomatic `@playwright/test` scripts.
- Implement multi-strategy locator ranker with resilience scoring.

### Phase 4: Autonomous Self-Healing Loop & GitHub PR Bot
- Implement test execution wrapper catching assertion and locator errors.
- Build AST-based locator rewriting engine.
- Integrate GitHub API for automated branch creation and PR submission.

### Phase 5: Embedded Cockpit Dashboard
- Implement WebSocket video streaming on port 8484.
- Render interactive bounding box overlays and self-healing diff logs.

### Phase 6: Verification and Benchmarks
- Memory ceiling: strictly $< 25\text{MB}$ RSS during active test sessions.
- Verify 100% self-healing recovery rate on synthetic UI locator mutation benchmarks.

---

## 8. Engineering Enhancements and Extended Capabilities

To make `agenteye` production-grade across both VLM-backed and air-gapped CI environments, the architecture includes five additional subsystems beyond the core roadmap:

### 8.1 Set-of-Mark (SoM) Visual Prompting and Dual-Mode Grounding (`pkg/vlm`)
- Renders numbered bounding-box markers directly onto viewport screenshots before VLM inference (`som_overlay.go`). The VLM can reference both normalized coordinates `[x0, y0, x1, y1]` and numeric `som_id` tags, reducing spatial drift on dense forms and toolbars.
- Includes a deterministic offline semantic grounder (`heuristic.go`) that scores live DOM and accessibility candidates using tokenized BM25/fuzzy matching, ARIA role weighting, placeholder/label proximity, and visibility/prominence heuristics. In `auto` mode, `agenteye` uses configured VLMs (`ollama`, `anthropic`, `openai`) and falls back cleanly to semantic grounding when no model endpoint is available.

### 8.2 Natural Language Story Planner (`pkg/synthesizer/planner.go`)
- Decomposes multi-clause user stories (for example, `"Log in as test user, add item to cart, apply promo SAVE20, and verify total"`) into typed action steps (`navigate`, `fill`, `click`, `select`, `press`, `hover`, `assert_text`, `assert_visible`, `assert_url`).
- Executes each step sequentially in headless Chrome while collecting real DOM targets, then synthesizes verified TypeScript Playwright scripts and optional Page Object Model (`--pom`) classes.

### 8.3 Extended Visual Defect Invariants and Perceptual Diffing (`pkg/audit`)
- Extends wrapping and overlap checks with text clipping (`scrollWidth > clientWidth` / `scrollHeight > clientHeight`), horizontal page overflow beyond the viewport width, off-screen interactive element clipping, and zero-area clickable nodes.
- Implements pure Go perceptual diffing (`visual_diff.go`) comparing baseline and current PNG/JPEG captures across pixel MAE and block-level structural similarity (SSIM), emitting an annotated diff PNG image and changed-region bounding boxes.

### 8.4 Healed Locator Memory and Fingerprint Store (`pkg/healer/memory.go`)
- Persists historical healing events in `.agenteye/memory.json` with pre/post locators, element fingerprints (tag, ARIA role, accessible text, bounding box), visual diff metrics, and GitHub PR URLs.
- Enables instant cross-run recall in CI and powers the Cockpit Self-Healing Diff Studio timeline.

### 8.5 Real-Time RSS Telemetry and GitHub Actions Workflow (`pkg/telemetry`, `.github/workflows`)
- Tracks Go runtime heap, goroutine count, and OS process RSS working set (`syscall` / `/proc/self/statm`) to enforce and report compliance with the `< 25MB` RSS target.
- Ships a ready-to-use GitHub Actions CI workflow (`.github/workflows/ci.yml`) and a reusable self-healing job template.

<p align="center">
  <img src="docs/images/logo.png?raw=true" alt="agenteye Logo" width="130" style="border-radius: 24px;" />
</p>

<h1 align="center">agenteye</h1>

<p align="center">
  <a href="https://github.com/alexandrmotologa/agenteye/actions"><img src="https://img.shields.io/github/actions/workflow/status/alexandrmotologa/agenteye/ci.yml?branch=main&style=flat-square" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go" alt="Go 1.24+" />
  <img src="https://img.shields.io/badge/Playwright-TypeScript-2EAD33?style=flat-square&logo=playwright" alt="Playwright TypeScript" />
  <img src="https://img.shields.io/badge/RSS_Memory-%3C25MB-10B981?style=flat-square" alt="Memory under 25MB RSS" />
  <img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT License" />
</p>

`agenteye` is a Go CLI and Chrome DevTools Protocol (CDP) agent that turns natural language test stories into TypeScript Playwright scripts, audits pages for visual and runtime defects, and repairs broken selectors when UI code changes in CI.

## Live Demo

<p align="center">
  <img src="docs/images/agenteye_demo.gif?raw=true" alt="agenteye Cockpit Live Demo" width="900" />
</p>

## Capabilities

- **Natural language to Playwright synthesis**: Connects to headless Chrome over pure Go WebSockets (`pkg/ws`, `pkg/browser`), captures rendered viewports and DOM/accessibility trees, grounds steps with Vision-Language Models (Ollama Qwen2.5-VL, Claude 3.5 Sonnet, GPT-4o) or offline semantic matching, and writes `@playwright/test` TypeScript specs with optional Page Object Models (`--pom`) and closed-loop adaptive planning (`--adaptive`).
- **Interactive recording (`agenteye watch`)**: Opens Chrome, listens to live user clicks, selects, and inputs through CDP bindings, ranks resilient locators in real time, and writes a `.spec.ts` file on exit.
- **Set-of-Mark, GIoU alignment, and privacy scrubbing**: Draws numbered bounding-box markers on screenshots before VLM inference (`pkg/vlm/som_overlay.go`), aligns predictions to DOM nodes with Generalized Intersection over Union (`GIoU`), and redacts password/token inputs before sending images or DOM text to cloud vision providers (`pkg/vlm/privacy.go`).
- **Multi-viewport visual, WCAG, and runtime audit**: Checks `390x844`, `1440x900`, `1920x1080`, or custom viewports for single-line button/tab wrapping, overlapping interactive elements, clipped text, horizontal overflow, WCAG 2.1 contrast ratios, console errors, JS exceptions, and HTTP `>= 400` responses, with managed baselines and JSON, SARIF, or HTML export (`pkg/audit`).
- **Autonomous self-healing and animated GIF diffs**: Intercepts Playwright timeouts, strict-mode duplicate locator errors, and stability errors, replays steps in Chrome up to the failing line, relocates the changed element, patches TypeScript files in-place (`pkg/healer/ast_patcher.go`), verifies the suite passes, encodes a pure Go before/after GIF (`pkg/audit/gif.go`), stores history in `.agenteye/memory.json`, and opens a GitHub Pull Request (`pkg/healer/github.go`).
- **Embedded Web Cockpit and MCP server**: Serves a live canvas stream with remote click/type control, bounding-box inspection, defect tables, and the Self-Healing Diff Studio on port `8484` (`pkg/cockpit`), and exposes `agenteye` tools to external coding agents over MCP stdio (`agenteye mcp`).

## Cockpit Screenshots

### Live Canvas, Bounding-Box Inspection, and Playwright Synthesis

![agenteye Cockpit Live Synthesis](docs/images/cockpit_synthesis.png?raw=true)

### Multi-Viewport Layout, WCAG, and Runtime Defect Audit

![agenteye Cockpit Visual Defects](docs/images/cockpit_defects.png?raw=true)

### Autonomous Self-Healing Diff Studio (Code Diff + Before/After GIF)

![agenteye Cockpit Self-Healing Diff Studio](docs/images/cockpit_healing.png?raw=true)

### Responsive Mobile Layout (390x844)

<p align="center">
  <img src="docs/images/cockpit_mobile.png?raw=true" alt="agenteye Cockpit Mobile 390x844" width="360" />
</p>

## Requirements

- Go `1.24` or newer
- Google Chrome, Chromium, or Microsoft Edge installed locally (or `--cdp-url` pointing to a running browser)
- Node.js and `@playwright/test` in target test repositories when using `agenteye run` or `agenteye bench`
- `git` and `gh` (or `GITHUB_TOKEN`) when opening automated Pull Requests

## Installation

```bash
git clone https://github.com/alexandrmotologa/agenteye.git
cd agenteye
go build -o agenteye ./cmd/agenteye
./agenteye doctor
```

On Windows PowerShell:

```powershell
go build -o agenteye.exe ./cmd/agenteye
.\agenteye.exe doctor
```

## Quick Start

### 1. Initialize workspace defaults

```bash
agenteye init --url "http://127.0.0.1:4173" --suite-dir ./examples/shop-e2e
```

### 2. Generate a Playwright test from a user story

```bash
agenteye generate \
  --url "http://127.0.0.1:4173/" \
  --story 'Click Add to Cart, enter "SAVE20" in promo code, click Apply Discount, and verify total shows "$80.00"' \
  --out ./examples/shop-e2e/tests/checkout.spec.ts \
  --cockpit
```

### 3. Record live interactions (`watch`)

```bash
agenteye watch --url "http://127.0.0.1:4173/" --out ./examples/shop-e2e/tests/recorded.spec.ts
```

### 4. Audit layout, WCAG contrast, and console/network errors

```bash
agenteye audit \
  --url "http://127.0.0.1:4173/?defect=1" \
  --viewports "390x844,1440x900,1920x1080" \
  --format sarif \
  --report ./reports/visual_defects.sarif \
  --fail-on-defects
```

### 5. Run Playwright with self-healing and synthetic benchmark

```bash
agenteye run \
  --dir ./examples/shop-e2e \
  --suite tests/broken-checkout.spec.ts \
  --heal \
  --github-pr \
  --repo alexandrmotologa/agenteye

agenteye bench --dir ./examples/shop-e2e
```

### 6. Launch the Web Cockpit or MCP server

```bash
agenteye cockpit --port 8484 --url "http://127.0.0.1:4173/"
agenteye mcp
```

Open `http://127.0.0.1:8484` in your browser to inspect DOM bounding boxes, click remotely on the live stream, generate tests interactively, view defects, and review before/after GIF healing diffs.

## Project Layout

```text
cmd/agenteye/        CLI entry point (init, generate, run, audit, watch, cockpit, mcp, bench, doctor)
pkg/ws/              Pure Go RFC 6455 WebSocket client and server
pkg/browser/         Headless Chrome launcher, CDP RPC client, DOM/a11y extractor, auth state, watch hooks
pkg/vlm/             VLM clients (Ollama, Claude, OpenAI), SoM overlay, GIoU, heuristic grounder, PII scrubber
pkg/synthesizer/     Story planner, adaptive closed-loop stepper, watch recorder, resilience scorer, TS/POM generator
pkg/audit/           Layout defects, WCAG contrast, console/network errors, SSIM diff, GIF encoder, SARIF/HTML export
pkg/healer/          Playwright failure parser, TS AST/strict/stability patcher, memory store, GitHub PR bot
pkg/cockpit/         Embedded HTTP/WebSocket studio UI on port 8484 with remote browser control
pkg/mcp/             Model Context Protocol (MCP) JSON-RPC 2.0 server over stdio
pkg/bench/           Synthetic UI locator mutation recovery benchmark
pkg/config/          Project-level .agenteye/config.json loader and initializer
pkg/telemetry/       Cross-platform OS RSS and Go heap memory sampler
examples/shop-e2e/   Self-contained demo web app and Playwright E2E fixture
docs/                Architecture notes, CLI reference, and visual assets
```

## Documentation

- [Architecture and Algorithms](docs/architecture.md)
- [CLI Reference](docs/cli-reference.md)
- [Engineering Master Plan](MASTER_PLAN.md)

## Development and Tests

```bash
go test -v ./...
```

## License

MIT

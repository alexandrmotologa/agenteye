# agenteye

`agenteye` is a Go CLI and Chrome DevTools Protocol (CDP) agent that turns natural language test stories into TypeScript Playwright scripts, audits pages for visual layout defects, and repairs broken selectors when UI changes fail CI.

## Capabilities

- **Natural language to Playwright synthesis**: Connects to headless Chrome over pure Go WebSockets (`pkg/ws`, `pkg/browser`), captures rendered viewports and DOM/accessibility trees, grounds steps with Vision-Language Models (Ollama Qwen2.5-VL, Claude 3.5 Sonnet, GPT-4o) or offline semantic matching, and writes `@playwright/test` TypeScript specs with optional Page Object Models (`--pom`).
- **Set-of-Mark and GIoU alignment**: Draws numbered bounding-box markers on screenshots before VLM inference (`pkg/vlm/som_overlay.go`) and aligns predicted coordinates to DOM nodes using Generalized Intersection over Union (`GIoU`).
- **Resilience locator ranking**: Scores candidate locators across `Role`, `TestId`, `Label`, `Placeholder`, `Text`, `CSS`, and `XPath` using uniqueness, semantic purity, and DOM depth (`pkg/synthesizer/locators.go`).
- **Multi-viewport visual audit**: Checks `390x844`, `1440x900`, `1920x1080`, or custom viewports for single-line button/tab wrapping, overlapping interactive elements, clipped text, and horizontal overflow, and computes block SSIM visual diffs (`pkg/audit`).
- **Autonomous self-healing and PR creation**: Intercepts Playwright locator timeouts, replays the flow in Chrome up to the failing step, relocates the changed element, rewrites the TypeScript locator call in-place (`pkg/healer/ast_patcher.go`), verifies the suite passes, persists repair history in `.agenteye/memory.json`, and opens a GitHub Pull Request (`pkg/healer/github.go`).
- **Embedded Web Cockpit**: Serves a live canvas stream, bounding-box inspector, defect table, and Self-Healing Diff Studio on port `8484` (`pkg/cockpit`) with Go daemon memory usage below `25 MB` RSS.

## Requirements

- Go `1.24` or newer
- Google Chrome, Chromium, or Microsoft Edge installed locally (or `--cdp-url` pointing to a running browser)
- Node.js and `@playwright/test` in target test repositories when using `agenteye run`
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

### 1. Generate a Playwright test from a user story

```bash
agenteye generate \
  --url "http://127.0.0.1:4173/" \
  --story 'Click Add to Cart, enter "SAVE20" in promo code, click Apply Discount, and verify total shows "$80.00"' \
  --out ./examples/shop-e2e/tests/checkout.spec.ts \
  --cockpit
```

### 2. Audit a web page for layout defects

```bash
agenteye audit \
  --url "http://127.0.0.1:4173/?defect=1" \
  --viewports "390x844,1440x900,1920x1080" \
  --report ./reports/visual_defects.json \
  --fail-on-defects
```

### 3. Run Playwright with self-healing enabled

```bash
agenteye run \
  --dir ./examples/shop-e2e \
  --suite tests/broken-checkout.spec.ts \
  --heal \
  --github-pr \
  --repo alexandrmotologa/agenteye
```

### 4. Launch the Web Cockpit

```bash
agenteye cockpit --port 8484 --url "http://127.0.0.1:4173/"
```

Open `http://127.0.0.1:8484` in your browser to inspect DOM bounding boxes, generate tests interactively, view layout defects, and review self-healing diffs.

## Project Layout

```text
cmd/agenteye/        CLI entry point (generate, run, audit, cockpit, doctor)
pkg/ws/              Pure Go RFC 6455 WebSocket client and server
pkg/browser/         Headless Chrome launcher, CDP RPC client, DOM/a11y extractor
pkg/vlm/             VLM clients (Ollama, Claude, OpenAI), SoM overlay, GIoU, heuristic grounder
pkg/synthesizer/     Story planner, resilience scorer, Playwright TS/POM generator
pkg/audit/           Layout defect invariants and block-SSIM perceptual image diff
pkg/healer/          Playwright failure parser, TS locator patcher, memory store, GitHub PR bot
pkg/cockpit/         Embedded HTTP/WebSocket studio UI on port 8484
pkg/telemetry/       Cross-platform OS RSS and Go heap memory sampler
examples/shop-e2e/   Self-contained demo web app and Playwright E2E fixture
docs/                Architecture notes and full CLI reference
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

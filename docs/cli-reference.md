# CLI Reference

## Commands

### `agenteye init`

Creates `.agenteye/config.json` with project defaults (`base_url`, `viewports`, `suite_dir`, `baseline_dir`, `cockpit_port`, `memory_budget_mb`).

```bash
agenteye init --url "http://127.0.0.1:4173" --suite-dir ./examples/shop-e2e --repo owner/repo
```

### `agenteye generate`

Drives a headless browser through a natural language story, grounds each action visually, and writes a TypeScript Playwright test.

```bash
agenteye generate \
  --url "http://127.0.0.1:4173/" \
  --story 'Click Add to Cart, enter "SAVE20" in promo code, click Apply Discount, and verify total shows "$80.00"' \
  --out ./tests/checkout.spec.ts \
  --pom CheckoutPage \
  --cockpit
```

Flags:
- `--url`: Target URL to open.
- `--story`: Natural language test scenario (required).
- `--out`: Output `.spec.ts` file path (default `./tests/generated.spec.ts`).
- `--pom`: Optional Page Object Model class name (writes `<kebab-name>.page.ts` alongside the spec).
- `--test-name`: Custom test title in `test('...', ...)`.
- `--adaptive`: Use closed-loop Observe->Think->Act VLM stepping when a VLM provider is active.
- `--auth-state`: Playwright `storageState.json` file injected via CDP cookies and `localStorage`.
- `--provider`: `auto`, `ollama`, `anthropic`, `openai`, or `heuristic` (default `auto`).
- `--model`: Model name (for example `qwen2.5vl:7b`, `claude-3-5-sonnet-20241022`, `gpt-4o`).
- `--endpoint`: Custom VLM HTTP endpoint URL.
- `--viewport`: `WIDTHxHEIGHT` (default `1440x900`).
- `--chrome-bin`: Explicit path to Chrome, Chromium, or Edge binary.
- `--cdp-url`: Connect to an already-running Chrome DevTools endpoint.
- `--cockpit`: Stream live progress to the Web Cockpit.
- `--port`: Cockpit HTTP port (default `8484`).
- `--headless`: Run Chrome headless (default `true`).

### `agenteye watch`

Launches Chrome with live interaction hooks and converts real clicks, selects, and text inputs into a ranked TypeScript Playwright test on exit (`Ctrl+C`).

```bash
agenteye watch --url "http://127.0.0.1:4173/" --out ./tests/recorded.spec.ts --cockpit
```

### `agenteye run`

Executes a Playwright test suite and repairs broken locators, strict-mode collisions, and stability waits when `--heal` is enabled.

```bash
agenteye run \
  --dir ./examples/shop-e2e \
  --suite tests/broken-checkout.spec.ts \
  --heal \
  --max-retries 3 \
  --github-pr \
  --repo owner/repo
```

Flags:
- `--dir`: Working directory containing `playwright.config.ts`.
- `--suite`: Specific test file or glob passed to `npx playwright test`.
- `--heal`: Enable visual self-healing on failures (default `true`).
- `--max-retries`: Maximum heal-and-verify passes (default `2`).
- `--github-pr`: Create a Git branch, push healed tests, and open a PR (default `false`).
- `--repo`: GitHub repository slug (`owner/repo`).
- `--base-branch`: PR base branch (defaults to current branch).
- `--dry-run-pr`: Build the PR branch identifier locally without pushing to GitHub.
- `--auth-state`, `--provider`, `--model`, `--chrome-bin`, `--cockpit`, `--port`: Same as `generate`.

### `agenteye audit`

Inspects a live URL across one or more viewports for text wrapping, overlapping controls, clipping, horizontal overflow, WCAG 2.1 contrast, console errors, JS exceptions, and HTTP `>= 400` network errors.

```bash
agenteye audit \
  --url "https://app.example.com/dashboard" \
  --viewports "390x844,1440x900,1920x1080" \
  --format sarif \
  --report ./reports/visual_defects.sarif \
  --fail-on-defects
```

Flags:
- `--url`: Target URL to audit.
- `--viewports`: Comma-separated `WxH` list (default `390x844,1440x900,1920x1080`).
- `--report`: Write report output to disk.
- `--format`: Report format (`json`, `sarif`, or `html`).
- `--baseline`: Compare final viewport capture against a baseline PNG/JPEG screenshot.
- `--baseline-dir`: Managed baseline directory (default `.agenteye/baselines`).
- `--update-baseline`: Save current viewport screenshots into `--baseline-dir`.
- `--diff-out`: Write magenta-highlighted perceptual diff PNG.
- `--auth-state`: Playwright `storageState.json` path.
- `--fail-on-defects`: Exit with code 1 if any defect is detected.

### `agenteye cockpit`

Starts the standalone Cockpit UI on port `8484`.

```bash
agenteye cockpit --port 8484 --url "http://127.0.0.1:4173/"
```

### `agenteye mcp`

Starts the Model Context Protocol (MCP) JSON-RPC 2.0 server over `stdin`/`stdout`, exposing `agenteye_audit`, `agenteye_synthesize`, `agenteye_heal`, and `agenteye_snapshot_dom`.

### `agenteye bench`

Runs real Chrome and Playwright across synthetic UI mutation cases (renamed ID, refactored `data-testid`, tag-to-role swap, container relocation, strict-mode duplicate) and reports recovery rate, latency, and peak RSS memory.

```bash
agenteye bench --dir ./examples/shop-e2e --out ./reports/bench.json
```

### `agenteye doctor`

Checks local availability of Chrome/Edge, `node`, `npx`, `git`, `gh`, active VLM provider configuration, and current Go RSS memory usage.

## Environment Variables

- `ANTHROPIC_API_KEY`: Enables Anthropic Claude vision grounding when `--provider auto` is used.
- `OPENAI_API_KEY`: Enables OpenAI GPT-4o vision grounding when `--provider auto` is used.
- `OLLAMA_HOST`: Ollama base URL (default `http://127.0.0.1:11434`).
- `AGENTEYE_OLLAMA_MODEL`: Default Ollama vision model (default `qwen2.5vl:7b`).
- `AGENTEYE_CHROME_BIN`: Overrides browser binary auto-discovery.
- `GITHUB_TOKEN` / `GH_TOKEN`: GitHub REST API token for PR creation (falls back to authenticated `gh` CLI).

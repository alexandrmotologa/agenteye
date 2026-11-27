# CLI Reference

## Commands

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
- `--url`: Target URL to open (required).
- `--story`: Natural language test scenario (required).
- `--out`: Output `.spec.ts` file path (default `./tests/generated.spec.ts`).
- `--pom`: Optional Page Object Model class name (writes `<kebab-name>.page.ts` alongside the spec).
- `--test-name`: Custom test title in `test('...', ...)`.
- `--provider`: `auto`, `ollama`, `anthropic`, `openai`, or `heuristic` (default `auto`).
- `--model`: Model name (for example `qwen2.5vl:7b`, `claude-3-5-sonnet-20241022`, `gpt-4o`).
- `--endpoint`: Custom VLM HTTP endpoint URL.
- `--viewport`: `WIDTHxHEIGHT` (default `1440x900`).
- `--chrome-bin`: Explicit path to Chrome, Chromium, or Edge binary.
- `--cdp-url`: Connect to an already-running Chrome DevTools endpoint.
- `--cockpit`: Stream live progress to the Web Cockpit.
- `--port`: Cockpit HTTP port (default `8484`).
- `--headless`: Run Chrome headless (default `true`).

### `agenteye run`

Executes a Playwright test suite and repairs broken locators when `--heal` is enabled.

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
- `--dir`: Working directory containing `playwright.config.ts` (default `.`).
- `--suite`: Specific test file or glob passed to `npx playwright test`.
- `--heal`: Enable visual self-healing on locator failures (default `true`).
- `--max-retries`: Maximum heal-and-verify passes (default `2`).
- `--github-pr`: Create a Git branch, push healed tests, and open a PR (default `false`).
- `--repo`: GitHub repository slug (`owner/repo`).
- `--base-branch`: PR base branch (defaults to current branch).
- `--dry-run-pr`: Build the PR branch identifier locally without pushing to GitHub.
- `--provider`, `--model`, `--chrome-bin`, `--cockpit`, `--port`: Same as `generate`.

### `agenteye audit`

Inspects a live URL across one or more viewports for text wrapping, overlapping controls, clipping, and horizontal overflow.

```bash
agenteye audit \
  --url "https://app.example.com/dashboard" \
  --viewports "390x844,1440x900,1920x1080" \
  --report ./reports/visual_defects.json \
  --fail-on-defects
```

Flags:
- `--url`: Target URL to audit (required).
- `--viewports`: Comma-separated `WxH` list (default `390x844,1440x900,1920x1080`).
- `--report`: Write JSON audit report to disk.
- `--baseline`: Compare final viewport capture against a baseline PNG/JPEG screenshot.
- `--diff-out`: Write magenta-highlighted perceptual diff PNG.
- `--fail-on-defects`: Exit with code 1 if any layout defect is detected.

### `agenteye cockpit`

Starts the standalone Cockpit UI on port `8484`.

```bash
agenteye cockpit --port 8484 --url "http://127.0.0.1:4173/"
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

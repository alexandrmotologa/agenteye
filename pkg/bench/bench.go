package bench

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/alexandrmotologa/agenteye/pkg/browser"
	"github.com/alexandrmotologa/agenteye/pkg/healer"
	"github.com/alexandrmotologa/agenteye/pkg/telemetry"
	"github.com/alexandrmotologa/agenteye/pkg/vlm"
)

// CaseResult holds metrics for a single UI mutation recovery benchmark case.
type CaseResult struct {
	Name       string  `json:"name"`
	Recovered  bool    `json:"recovered"`
	DurationMs int64   `json:"duration_ms"`
	OldLocator string  `json:"old_locator"`
	NewLocator string  `json:"new_locator"`
	Strategy   string  `json:"strategy"`
	Resilience float64 `json:"resilience"`
}

// Report aggregates recovery rate, latency, and peak Go RSS across synthetic UI mutations.
type Report struct {
	TotalCases   int          `json:"total_cases"`
	Recovered    int          `json:"recovered"`
	RecoveryRate float64      `json:"recovery_rate_pct"`
	AvgLatencyMs int64        `json:"avg_latency_ms"`
	PeakRSSMB    float64      `json:"peak_rss_mb"`
	WithinBudget bool         `json:"within_budget"`
	Cases        []CaseResult `json:"cases"`
}

type mutationCase struct {
	name       string
	html       string
	specBody   string
	assertPath string
}

// RunMutationBenchmark runs real Chrome + Playwright self-healing across synthetic UI locator mutations.
func RunMutationBenchmark(ctx context.Context, suiteDir string, grounder *vlm.Client, chromeBin string) (*Report, error) {
	if suiteDir == "" {
		suiteDir = filepath.Join("examples", "shop-e2e")
	}
	if _, err := os.Stat(filepath.Join(suiteDir, "node_modules", "@playwright", "test")); err != nil {
		return nil, fmt.Errorf("playwright not installed in %s; run npm install first", suiteDir)
	}

	cases := []mutationCase{
		{
			name: "renamed-button-id",
			html: `<!doctype html><html><body><button id="checkout-cta-v2">Checkout</button><p id="msg">Ready</p>
			<script>document.getElementById('checkout-cta-v2').onclick=()=>document.getElementById('msg').textContent='Ordered';</script></body></html>`,
			specBody: `import { test, expect } from '@playwright/test';
test('renamed-button-id', async ({ page }) => {
  await page.goto('%s');
  // Click Checkout
  await page.locator('#checkout-btn-v1').click();
  await expect(page.locator('#msg')).toHaveText('Ordered');
});`,
		},
		{
			name: "testid-refactor",
			html: `<!doctype html><html><body><button data-testid="save-profile-v2" aria-label="Save Profile">Save Profile</button><p id="msg">Idle</p>
			<script>document.querySelector('[data-testid="save-profile-v2"]').onclick=()=>document.getElementById('msg').textContent='Saved';</script></body></html>`,
			specBody: `import { test, expect } from '@playwright/test';
test('testid-refactor', async ({ page }) => {
  await page.goto('%s');
  // Click Save Profile
  await page.getByTestId('old-save-profile').click();
  await expect(page.locator('#msg')).toHaveText('Saved');
});`,
		},
		{
			name: "tag-to-role-button",
			html: `<!doctype html><html><body><div tabindex="0" role="button" aria-label="Submit Order" onclick="document.getElementById('msg').textContent='Submitted'">Submit Order</div><p id="msg">Pending</p></body></html>`,
			specBody: `import { test, expect } from '@playwright/test';
test('tag-to-role-button', async ({ page }) => {
  await page.goto('%s');
  // Click Submit Order
  await page.locator('#submit-order-btn').click();
  await expect(page.locator('#msg')).toHaveText('Submitted');
});`,
		},
		{
			name: "nested-container-move",
			html: `<!doctype html><html><body><section class="panel"><div class="actions"><button id="redeem-v2">Apply Coupon</button></div></section><p id="msg">Full</p>
			<script>document.getElementById('redeem-v2').onclick=()=>document.getElementById('msg').textContent='Discounted';</script></body></html>`,
			specBody: `import { test, expect } from '@playwright/test';
test('nested-container-move', async ({ page }) => {
  await page.goto('%s');
  // Click Apply Coupon
  await page.locator('header > nav > button.old-coupon').click();
  await expect(page.locator('#msg')).toHaveText('Discounted');
});`,
		},
		{
			name: "strict-mode-duplicate",
			html: `<!doctype html><html><body><button onclick="document.getElementById('msg').textContent='Confirmed'">Confirm</button><button>Confirm</button><p id="msg">Wait</p></body></html>`,
			specBody: `import { test, expect } from '@playwright/test';
test('strict-mode-duplicate', async ({ page }) => {
  await page.goto('%s');
  // Click Confirm
  await page.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.locator('#msg')).toHaveText('Confirmed');
});`,
		},
	}

	var activeHTML string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(activeHTML))
	}))
	defer srv.Close()

	benchDir := filepath.Join(suiteDir, "tests", ".bench_tmp")
	if err := os.MkdirAll(benchDir, 0755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(benchDir)

	rep := &Report{TotalCases: len(cases)}
	var totalMs int64

	for _, c := range cases {
		activeHTML = c.html
		specFile := filepath.Join(benchDir, c.name+".spec.ts")
		if err := os.WriteFile(specFile, []byte(fmt.Sprintf(c.specBody, srv.URL)), 0644); err != nil {
			return nil, err
		}

		start := time.Now()
		runRep, err := healer.HealSuite(ctx, grounder, browser.LaunchOptions{
			BinaryPath: chromeBin,
			Headless:   true,
			Viewport:   browser.Viewport{Name: "desktop", Width: 1280, Height: 720, Scale: 1},
		}, healer.RunOptions{
			SuiteDir:    suiteDir,
			SuiteArg:    filepath.ToSlash(filepath.Join("tests", ".bench_tmp", c.name+".spec.ts")),
			Heal:        true,
			MaxRetries:  2,
			ArtifactDir: filepath.Join(os.TempDir(), "agenteye-bench-artifacts"),
			MemoryPath:  filepath.Join(os.TempDir(), "agenteye-bench-mem.json"),
		})
		dur := time.Since(start).Milliseconds()
		totalMs += dur

		snap := telemetry.Sample(telemetry.DefaultCeilingMB)
		if snap.RSSMB > rep.PeakRSSMB {
			rep.PeakRSSMB = snap.RSSMB
		}

		cr := CaseResult{
			Name:       c.name,
			Recovered:  err == nil && runRep != nil && runRep.FinalPassed,
			DurationMs: dur,
		}
		if runRep != nil && len(runRep.Healed) > 0 {
			last := runRep.Healed[len(runRep.Healed)-1]
			cr.OldLocator = last.OldLocator
			cr.NewLocator = last.NewLocator
			cr.Strategy = last.Strategy
			cr.Resilience = last.Resilience
		}
		if cr.Recovered {
			rep.Recovered++
		}
		rep.Cases = append(rep.Cases, cr)
	}

	if rep.TotalCases > 0 {
		rep.RecoveryRate = float64(rep.Recovered) * 100.0 / float64(rep.TotalCases)
		rep.AvgLatencyMs = totalMs / int64(rep.TotalCases)
	}
	rep.WithinBudget = rep.PeakRSSMB <= telemetry.DefaultCeilingMB
	return rep, nil
}

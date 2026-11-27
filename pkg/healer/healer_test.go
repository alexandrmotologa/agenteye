package healer

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestASTPatcherAndMemoryStore(t *testing.T) {
	src := `import { test, expect } from '@playwright/test';

test('checkout flow', async ({ page }) => {
  await page.goto('http://127.0.0.1:8080');
  // Enter promo code
  await page.getByPlaceholder('Promo code').fill('SAVE20');
  // Click Apply Discount
  await page.locator('#old-apply-btn').click();
  await expect(page.getByText('Total: $80')).toBeVisible();
});
`
	if u := ExtractGotoURL(src); u != "http://127.0.0.1:8080" {
		t.Fatalf("unexpected goto URL: %q", u)
	}

	steps := ExtractStepsBeforeLine(src, 8)
	if len(steps) != 1 || steps[0].Action != "fill" || steps[0].Value != "SAVE20" {
		t.Fatalf("unexpected pre-failure replay steps: %+v", steps)
	}

	updated, oldExpr, diff, err := PatchLocatorInSource(src, 8, "locator('#old-apply-btn')", "page.getByRole('button', { name: 'Apply Discount' })")
	if err != nil {
		t.Fatalf("PatchLocatorInSource failed: %v", err)
	}
	if oldExpr != "page.locator('#old-apply-btn')" {
		t.Fatalf("unexpected oldExpr: %q", oldExpr)
	}
	if !strings.Contains(updated, "await page.getByRole('button', { name: 'Apply Discount' }).click();") {
		t.Fatalf("unexpected patched source:\n%s", updated)
	}
	if !strings.Contains(diff, "-  await page.locator('#old-apply-btn').click();") {
		t.Fatalf("unexpected unified diff:\n%s", diff)
	}

	// Test MemoryStore persistence
	memPath := filepath.Join(t.TempDir(), "memory.json")
	store, err := OpenMemoryStore(memPath)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Append(HealingEvent{
		ID:         "heal-1",
		TestFile:   "checkout.spec.ts",
		Line:       8,
		OldLocator: oldExpr,
		NewLocator: "page.getByRole('button', { name: 'Apply Discount' })",
		Strategy:   "Role",
		Resilience: 0.95,
		CodeDiff:   diff,
	})
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := OpenMemoryStore(memPath)
	if err != nil {
		t.Fatal(err)
	}
	list := reloaded.List()
	if len(list) != 1 || list[0].Resilience != 0.95 {
		t.Fatalf("unexpected memory store contents: %+v", list)
	}

	// Test StrictMode & StabilityWait patchers
	ambig := `await page.getByRole('button', { name: 'Confirm' }).click();`
	strictUpdated, _, _, _, err := PatchStrictModeInSource(ambig, 1, "getByRole('button', { name: 'Confirm' })")
	if err != nil || !strings.Contains(strictUpdated, ".first().click();") {
		t.Fatalf("PatchStrictModeInSource failed: err=%v out=%q", err, strictUpdated)
	}

	stabUpdated, _, _, _, err := PatchStabilityWaitInSource("  "+ambig, 1, "")
	if err != nil || !strings.Contains(stabUpdated, "toBeEnabled()") {
		t.Fatalf("PatchStabilityWaitInSource failed: err=%v out=%q", err, stabUpdated)
	}
}

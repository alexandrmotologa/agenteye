import { test, expect } from '@playwright/test';

test('legacy selectors break after redesign', async ({ page }) => {
  await page.goto('http://127.0.0.1:4173/?broken=1');
  // Click Add to Cart
  await page.locator('#add-to-cart-btn').click();
  // Enter promo code SAVE20
  await page.getByPlaceholder('Promo code').fill('SAVE20');
  // Click Apply Discount
  await page.locator('#apply-promo-btn').click();
  await expect(page.locator('#cart-total')).toContainText('$80.00');
});

import http from 'node:http';
import { URL } from 'node:url';

const port = parseInt(process.env.PORT || '4173', 10);

function renderPage(mode) {
  const isMutated = mode === 'broken';
  const hasDefect = mode === 'defect';

  const addBtnId = isMutated ? 'primary-cart-cta' : 'add-to-cart-btn';
  const addBtnLabel = isMutated ? 'Add Wireless Headphones to Cart' : 'Add to Cart';
  const applyBtnId = isMutated ? 'redeem-voucher-btn' : 'apply-promo-btn';
  const applyBtnTestId = isMutated ? 'redeem-voucher' : 'apply-promo';
  const applyBtnText = isMutated ? 'Apply Discount' : 'Apply Discount';

  return `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>Acoustic Labs — Checkout Demo</title>
  <style>
    body { font-family: system-ui, sans-serif; background: #0f172a; color: #f8fafc; margin: 0; padding: 32px; }
    .card { max-width: 560px; margin: 0 auto; background: #1e293b; border: 1px solid #334155; border-radius: 12px; padding: 24px; }
    h1 { margin-top: 0; font-size: 22px; }
    .row { display: flex; gap: 12px; align-items: center; margin: 16px 0; }
    input { flex: 1; padding: 10px 12px; border-radius: 8px; border: 1px solid #475569; background: #0f172a; color: #fff; }
    button { padding: 10px 16px; border-radius: 8px; border: none; background: #10b981; color: #052e16; font-weight: 600; cursor: pointer; white-space: nowrap; }
    .secondary { background: #38bdf8; color: #082f49; }
    .total { font-size: 20px; font-weight: 700; color: #34d399; margin-top: 16px; }
    ${hasDefect ? `
    #${addBtnId} { width: 92px; white-space: normal; line-height: 16px; }
    #${applyBtnId} { margin-left: -64px; }
    ` : ''}
  </style>
</head>
<body>
  <main class="card">
    <h1>Studio Wireless Headphones</h1>
    <p>Price: <strong id="unit-price">$100.00</strong></p>

    <div class="row">
      <button id="${addBtnId}" data-testid="cart-action" aria-label="${addBtnLabel}">${addBtnLabel}</button>
      <button id="wishlist-btn" class="secondary">Save for Later</button>
    </div>

    <div class="row">
      <input id="promo-input" type="text" placeholder="Promo code" aria-label="Promo code" />
      <button id="${applyBtnId}" data-testid="${applyBtnTestId}">${applyBtnText}</button>
    </div>

    <div class="total" id="cart-total">Total: $0.00</div>
    <p id="cart-status">Cart empty</p>
  </main>

  <script>
    let items = 0;
    let discount = 1.0;

    function update() {
      const total = (items * 100 * discount).toFixed(2);
      document.getElementById('cart-total').textContent = 'Total: $' + total;
      document.getElementById('cart-status').textContent = items > 0 ? items + ' item(s) in cart' : 'Cart empty';
    }

    document.getElementById('${addBtnId}').addEventListener('click', () => {
      items += 1;
      update();
    });

    document.getElementById('${applyBtnId}').addEventListener('click', () => {
      const val = document.getElementById('promo-input').value.trim().toUpperCase();
      discount = val === 'SAVE20' ? 0.8 : 1.0;
      update();
    });
  </script>
</body>
</html>`;
}

const server = http.createServer((req, res) => {
  const u = new URL(req.url, `http://127.0.0.1:${port}`);
  let mode = 'normal';
  if (u.searchParams.get('broken') === '1') mode = 'broken';
  if (u.searchParams.get('defect') === '1') mode = 'defect';
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
  res.end(renderPage(mode));
});

server.listen(port, '127.0.0.1', () => {
  console.log(`Shop demo running at http://127.0.0.1:${port}`);
});

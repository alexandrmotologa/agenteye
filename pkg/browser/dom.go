package browser

import (
	"context"
	"fmt"
)

const domExtractionScript = `(() => {
  const interactiveSelector = [
    'a[href]',
    'button',
    'input',
    'select',
    'textarea',
    '[role="button"]',
    '[role="link"]',
    '[role="tab"]',
    '[role="menuitem"]',
    '[role="checkbox"]',
    '[role="radio"]',
    '[role="switch"]',
    '[role="textbox"]',
    '[role="combobox"]',
    '[data-testid]',
    '[onclick]',
    'h1', 'h2', 'h3',
    '[class*="badge"]',
    '[class*="status"]',
    '[class*="total"]',
    '[class*="price"]',
    '[class*="alert"]',
    '[class*="message"]',
    '[class*="error"]',
    'p'
  ].join(',');

  function isVisible(el, rect, style) {
    if (style.display === 'none' || style.visibility === 'hidden' || parseFloat(style.opacity || '1') === 0) {
      return false;
    }
    if (rect.width <= 0 || rect.height <= 0) {
      return false;
    }
    return true;
  }

  function inferRole(el) {
    const explicit = el.getAttribute('role');
    if (explicit) return explicit;
    const tag = el.tagName.toLowerCase();
    if (tag === 'button') return 'button';
    if (tag === 'a' && el.hasAttribute('href')) return 'link';
    if (tag === 'select') return 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (tag === 'input') {
      const t = (el.getAttribute('type') || 'text').toLowerCase();
      if (t === 'submit' || t === 'button' || t === 'reset') return 'button';
      if (t === 'checkbox') return 'checkbox';
      if (t === 'radio') return 'radio';
      return 'textbox';
    }
    if (tag === 'h1' || tag === 'h2' || tag === 'h3') return 'heading';
    return '';
  }

  function getAccessibleName(el) {
    const aria = el.getAttribute('aria-label');
    if (aria && aria.trim()) return aria.trim();
    const labelledBy = el.getAttribute('aria-labelledby');
    if (labelledBy) {
      const lbl = document.getElementById(labelledBy);
      if (lbl && lbl.innerText) return lbl.innerText.trim();
    }
    if (el.id) {
      const forLbl = document.querySelector('label[for="' + CSS.escape(el.id) + '"]');
      if (forLbl && forLbl.innerText) return forLbl.innerText.trim();
    }
    const parentLabel = el.closest('label');
    if (parentLabel && parentLabel.innerText) {
      return parentLabel.innerText.trim();
    }
    const placeholder = el.getAttribute('placeholder');
    if (placeholder && placeholder.trim()) return placeholder.trim();
    const title = el.getAttribute('title');
    if (title && title.trim()) return title.trim();
    const alt = el.getAttribute('alt');
    if (alt && alt.trim()) return alt.trim();
    const val = (el.tagName.toLowerCase() === 'input' && (el.type === 'submit' || el.type === 'button')) ? el.value : '';
    if (val && val.trim()) return val.trim();
    return (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim();
  }

  function computeDepth(el) {
    let d = 0;
    let cur = el;
    while (cur && cur.parentElement) {
      d++;
      cur = cur.parentElement;
    }
    return d;
  }

  function buildCSSSelector(el) {
    if (el.id) {
      const esc = '#' + CSS.escape(el.id);
      if (document.querySelectorAll(esc).length === 1) return esc;
    }
    const tid = el.getAttribute('data-testid');
    if (tid) {
      const s = '[data-testid="' + tid.replace(/"/g, '\\"') + '"]';
      if (document.querySelectorAll(s).length === 1) return s;
    }
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === Node.ELEMENT_NODE && cur.tagName.toLowerCase() !== 'html') {
      let part = cur.tagName.toLowerCase();
      if (cur.id) {
        part = '#' + CSS.escape(cur.id);
        parts.unshift(part);
        break;
      }
      const sibs = cur.parentElement ? Array.from(cur.parentElement.children).filter(c => c.tagName === cur.tagName) : [];
      if (sibs.length > 1) {
        const idx = sibs.indexOf(cur) + 1;
        part += ':nth-of-type(' + idx + ')';
      }
      parts.unshift(part);
      cur = cur.parentElement;
    }
    return parts.join(' > ');
  }

  function buildXPath(el) {
    if (el.id) return '//*[@id="' + el.id + '"]';
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === Node.ELEMENT_NODE) {
      let idx = 1;
      let sib = cur.previousElementSibling;
      while (sib) {
        if (sib.tagName === cur.tagName) idx++;
        sib = sib.previousElementSibling;
      }
      parts.unshift(cur.tagName.toLowerCase() + '[' + idx + ']');
      cur = cur.parentElement;
    }
    return '/' + parts.join('/');
  }

  const rawNodes = Array.from(document.querySelectorAll(interactiveSelector));
  const seen = new Set();
  const elements = [];
  let idx = 1;

  for (const el of rawNodes) {
    if (seen.has(el)) continue;
    seen.add(el);

    const rect = el.getBoundingClientRect();
    const style = window.getComputedStyle(el);
    const vis = isVisible(el, rect, style);
    const tag = el.tagName.toLowerCase();
    const role = inferRole(el);
    const isInteractive = ['a', 'button', 'input', 'select', 'textarea'].includes(tag) ||
      ['button', 'link', 'tab', 'menuitem', 'checkbox', 'radio', 'switch', 'textbox', 'combobox'].includes(role) ||
      el.hasAttribute('onclick');

    // Keep visible interactive nodes + key semantic text containers (headings, totals, status)
    if (!vis && !isInteractive) continue;
    const text = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim();
    if (!isInteractive && text.length === 0) continue;

    let lh = parseFloat(style.lineHeight);
    const fs = parseFloat(style.fontSize) || 16;
    if (isNaN(lh) || lh <= 0) {
      lh = fs * 1.25;
    }
    const padV = (parseFloat(style.paddingTop) || 0) +
      (parseFloat(style.paddingBottom) || 0) +
      (parseFloat(style.borderTopWidth) || 0) +
      (parseFloat(style.borderBottomWidth) || 0);

    elements.push({
      index: idx++,
      tag: tag,
      id: el.id || '',
      test_id: el.getAttribute('data-testid') || '',
      role: role,
      name: getAccessibleName(el).slice(0, 160),
      text: text.slice(0, 200),
      aria_label: el.getAttribute('aria-label') || '',
      placeholder: el.getAttribute('placeholder') || '',
      input_type: el.getAttribute('type') || '',
      href: el.getAttribute('href') || '',
      value: (typeof el.value === 'string' ? el.value : ''),
      classes: (typeof el.className === 'string' ? el.className : '').trim(),
      css_selector: buildCSSSelector(el),
      xpath: buildXPath(el),
      depth: computeDepth(el),
      box: {
        x: Math.round(rect.left * 100) / 100,
        y: Math.round(rect.top * 100) / 100,
        width: Math.round(rect.width * 100) / 100,
        height: Math.round(rect.height * 100) / 100
      },
      interactive: isInteractive,
      visible: vis,
      disabled: !!el.disabled || el.getAttribute('aria-disabled') === 'true',
      line_height: Math.round(lh * 100) / 100,
      font_size: Math.round(fs * 100) / 100,
      padding_v: Math.round(padV * 100) / 100,
      scroll_width: el.scrollWidth || 0,
      client_width: el.clientWidth || 0,
      scroll_height: el.scrollHeight || 0,
      client_height: el.clientHeight || 0,
      white_space: style.whiteSpace || '',
      overflow_x: style.overflowX || '',
      text_overflow: style.textOverflow || '',
      text_color: style.color || '',
      background_color: style.backgroundColor || ''
    });
  }

  return {
    metrics: {
      url: window.location.href,
      title: document.title || '',
      viewport_width: window.innerWidth,
      viewport_height: window.innerHeight,
      scroll_width: document.documentElement.scrollWidth,
      scroll_height: document.documentElement.scrollHeight
    },
    elements: elements
  };
})()`

// ExtractDOM collects live interactive and semantic DOM nodes with geometry and CSS metrics.
func (c *CDPClient) ExtractDOM(ctx context.Context) (*PageMetrics, []DOMElement, error) {
	var payload struct {
		Metrics  PageMetrics  `json:"metrics"`
		Elements []DOMElement `json:"elements"`
	}
	if err := c.Evaluate(ctx, domExtractionScript, &payload); err != nil {
		return nil, nil, fmt.Errorf("extract dom: %w", err)
	}
	return &payload.Metrics, payload.Elements, nil
}

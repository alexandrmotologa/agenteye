package browser

import (
	"context"
	"encoding/json"
)

// WatchEvent represents a user interaction captured live from the browser during `agenteye watch`.
type WatchEvent struct {
	Action string     `json:"action"` // click | fill | select
	Value  string     `json:"value,omitempty"`
	Target DOMElement `json:"target"`
}

const watchBinderScript = `(() => {
  if (window.__agenteyeWatchInstalled) return;
  window.__agenteyeWatchInstalled = true;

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
      if (t === 'submit' || t === 'button') return 'button';
      if (t === 'checkbox') return 'checkbox';
      if (t === 'radio') return 'radio';
      return 'textbox';
    }
    return '';
  }

  function accName(el) {
    return (el.getAttribute('aria-label') ||
      el.getAttribute('placeholder') ||
      el.innerText ||
      el.value ||
      '').replace(/\s+/g, ' ').trim().slice(0, 140);
  }

  function cssPath(el) {
    if (el.id) return '#' + CSS.escape(el.id);
    const tid = el.getAttribute('data-testid');
    if (tid) return '[data-testid="' + tid.replace(/"/g, '\\"') + '"]';
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === 1 && cur.tagName.toLowerCase() !== 'html') {
      let part = cur.tagName.toLowerCase();
      if (cur.id) { parts.unshift('#' + CSS.escape(cur.id)); break; }
      const sibs = cur.parentElement ? Array.from(cur.parentElement.children).filter(c => c.tagName === cur.tagName) : [];
      if (sibs.length > 1) part += ':nth-of-type(' + (sibs.indexOf(cur) + 1) + ')';
      parts.unshift(part);
      cur = cur.parentElement;
    }
    return parts.join(' > ');
  }

  function snapTarget(el) {
    const r = el.getBoundingClientRect();
    return {
      tag: el.tagName.toLowerCase(),
      id: el.id || '',
      test_id: el.getAttribute('data-testid') || '',
      role: inferRole(el),
      name: accName(el),
      text: (el.innerText || '').replace(/\s+/g, ' ').trim().slice(0, 140),
      aria_label: el.getAttribute('aria-label') || '',
      placeholder: el.getAttribute('placeholder') || '',
      input_type: el.getAttribute('type') || '',
      css_selector: cssPath(el),
      box: { x: r.left, y: r.top, width: r.width, height: r.height },
      interactive: true,
      visible: true
    };
  }

  document.addEventListener('click', (e) => {
    const el = e.target.closest('button,a,input[type="submit"],input[type="button"],[role="button"],[role="link"],[data-testid]') || e.target;
    if (!el || el.tagName === 'INPUT' && !['submit','button','checkbox','radio'].includes((el.type||'').toLowerCase())) return;
    window.__agenteyeRecord(JSON.stringify({ action: 'click', target: snapTarget(el) }));
  }, true);

  document.addEventListener('change', (e) => {
    const el = e.target;
    if (!el) return;
    const tag = el.tagName.toLowerCase();
    if (tag === 'select') {
      window.__agenteyeRecord(JSON.stringify({ action: 'select', value: el.value, target: snapTarget(el) }));
    } else if (tag === 'input' || tag === 'textarea') {
      if (!['submit','button'].includes((el.type||'').toLowerCase())) {
        window.__agenteyeRecord(JSON.stringify({ action: 'fill', value: el.value || '', target: snapTarget(el) }));
      }
    }
  }, true);
})();`

// InstallWatchListener binds __agenteyeRecord in the browser and streams real user interactions to onEvent.
func (c *CDPClient) InstallWatchListener(ctx context.Context, onEvent func(WatchEvent)) error {
	if err := c.Call(ctx, "Runtime.addBinding", map[string]any{"name": "__agenteyeRecord"}, nil); err != nil {
		return err
	}
	c.Subscribe("Runtime.bindingCalled", func(_ string, params json.RawMessage) {
		var call struct {
			Name    string `json:"name"`
			Payload string `json:"payload"`
		}
		if err := json.Unmarshal(params, &call); err != nil || call.Name != "__agenteyeRecord" {
			return
		}
		var evt WatchEvent
		if err := json.Unmarshal([]byte(call.Payload), &evt); err == nil && onEvent != nil {
			onEvent(evt)
		}
	})
	if err := c.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": watchBinderScript}, nil); err != nil {
		return err
	}
	return c.Evaluate(ctx, watchBinderScript, nil)
}

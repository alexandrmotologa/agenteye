package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// PlaywrightStorageState mirrors Playwright's storageState.json schema for authenticated testing.
type PlaywrightStorageState struct {
	Cookies []StorageCookie `json:"cookies"`
	Origins []StorageOrigin `json:"origins"`
}

// StorageCookie matches a Playwright/CDP cookie entry.
type StorageCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires,omitempty"`
	HTTPOnly bool    `json:"httpOnly,omitempty"`
	Secure   bool    `json:"secure,omitempty"`
	SameSite string  `json:"sameSite,omitempty"`
}

// StorageOrigin holds per-origin localStorage items.
type StorageOrigin struct {
	Origin       string `json:"origin"`
	LocalStorage []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"localStorage"`
}

// LoadStorageState injects cookies and localStorage from a Playwright storageState.json file into CDP.
func (c *CDPClient) LoadStorageState(ctx context.Context, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read storage state %s: %w", path, err)
	}
	var state PlaywrightStorageState
	if err := json.Unmarshal(raw, &state); err != nil {
		return fmt.Errorf("parse storage state %s: %w", path, err)
	}

	if len(state.Cookies) > 0 {
		cookies := make([]map[string]any, 0, len(state.Cookies))
		for _, ck := range state.Cookies {
			p := ck.Path
			if p == "" {
				p = "/"
			}
			item := map[string]any{
				"name":     ck.Name,
				"value":    ck.Value,
				"domain":   ck.Domain,
				"path":     p,
				"httpOnly": ck.HTTPOnly,
				"secure":   ck.Secure,
			}
			if ck.Expires > 0 {
				item["expires"] = ck.Expires
			}
			if ck.SameSite != "" {
				item["sameSite"] = ck.SameSite
			}
			cookies = append(cookies, item)
		}
		if err := c.Call(ctx, "Network.setCookies", map[string]any{"cookies": cookies}, nil); err != nil {
			return fmt.Errorf("set cookies: %w", err)
		}
	}

	if len(state.Origins) > 0 {
		originsJSON, _ := json.Marshal(state.Origins)
		script := fmt.Sprintf(`(() => {
			try {
				const origins = %s;
				const cur = window.location.origin;
				for (const o of origins) {
					if (o.origin === cur && Array.isArray(o.localStorage)) {
						for (const kv of o.localStorage) {
							window.localStorage.setItem(kv.name, kv.value);
						}
					}
				}
			} catch (_) {}
		})();`, string(originsJSON))
		if err := c.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": script}, nil); err != nil {
			return fmt.Errorf("register localStorage init script: %w", err)
		}
	}
	return nil
}

// SaveStorageState exports active cookies and current origin localStorage to Playwright storageState.json format.
func (c *CDPClient) SaveStorageState(ctx context.Context, path string) error {
	var res struct {
		Cookies []StorageCookie `json:"cookies"`
	}
	if err := c.Call(ctx, "Network.getAllCookies", nil, &res); err != nil {
		return fmt.Errorf("get cookies: %w", err)
	}

	var originData StorageOrigin
	_ = c.Evaluate(ctx, `(() => {
		const items = [];
		for (let i = 0; i < window.localStorage.length; i++) {
			const k = window.localStorage.key(i);
			items.push({ name: k, value: window.localStorage.getItem(k) || '' });
		}
		return { origin: window.location.origin, localStorage: items };
	})()`, &originData)

	state := PlaywrightStorageState{Cookies: res.Cookies}
	if strings.HasPrefix(originData.Origin, "http") && len(originData.LocalStorage) > 0 {
		state.Origins = []StorageOrigin{originData}
	}
	out, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0644)
}

package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"wpgo/internal/caps"
	"wpgo/internal/store"
)

// Store textarea settings are printed unescaped on public pages: a user without unfiltered_html
// (a shop manager) has their markup filtered, plain text is kept byte for byte, and an
// administrator keeps raw HTML.
func TestGooKsesTextarea(t *testing.T) {
	mgr := &store.User{ID: 2, Caps: caps.Grants{"manage_woocommerce": true}}
	admin := &store.User{ID: 1, Caps: caps.Grants{"unfiltered_html": true}}
	in := `<p>Members <strong>only</strong></p><script>steal()</script><img src=x onerror="steal()">`
	got := gooKsesTextarea(mgr, in)
	if strings.Contains(got, "<script") || strings.Contains(got, "onerror") || !strings.Contains(got, "<strong>only</strong>") {
		t.Fatalf("manager: %q", got)
	}
	if gooKsesTextarea(admin, in) != in {
		t.Fatal("administrator's markup changed")
	}
	if plain := "Rates & fees: 5 %\nline 2"; gooKsesTextarea(mgr, plain) != plain {
		t.Fatal("plain text changed")
	}
}

// The settings screen filters the textarea of a shop manager whose unfiltered_html was taken away
// (the default role has it, from the editor's, as in WooCommerce).
func TestGooSettingsTextareaKses(t *testing.T) {
	base, _, srv := gooSite(t)
	id := asCreateUser(t, srv, "txtmgr", "shop_manager", asStrongPass)
	if err := srv.store.SetUserCapExceptions(context.Background(), id, map[string]string{"unfiltered_html": "deny"}); err != nil {
		t.Fatal(err)
	}
	sm := asNewClient()
	if code, _, _ := asLogin(t, sm, base, "/wp-login", "txtmgr", asStrongPass); code != http.StatusFound {
		t.Fatalf("login: %d", code)
	}
	page := base + "/wp-admin/goocommerce?page=settings&tab=account"
	_, body, _ := get(t, sm, page)
	if !strings.Contains(body, "woocommerce_registration_privacy_policy_text") {
		t.Fatal("no privacy text field on the Accounts tab")
	}
	post(t, sm, page, url.Values{"_wpnonce": {formNonce(t, body)}, "save": {"Save changes"},
		"woocommerce_registration_privacy_policy_text": {`Read our <a href="/privacy">policy</a>.<script>steal()</script>`}})
	if v := srv.gooOptString("registration_privacy_policy_text"); strings.Contains(v, "<script") || !strings.Contains(v, `<a href="/privacy">policy</a>`) {
		t.Fatalf("stored: %q", v)
	}
}

// secBasic sends a JSON request with HTTP Basic credentials (an application password).
func secBasic(t *testing.T, method, u, login, pass, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.SetBasicAuth(login, pass)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, bodyOf(resp)
}

// A commerce-scoped token holds manage_woocommerce but not unfiltered_html: a price separator it
// saves must be a plain separator, and a separator stored by any other path is escaped inside
// wc_price(). Ordinary separators, entities included, keep working.
func TestGooTextSettingNoMarkupFromScopedToken(t *testing.T) {
	base, _, srv := gooSite(t)
	ctx := context.Background()
	pass, _, err := srv.createAppPassword(ctx, 1, "Shop agent", "", "commerce")
	if err != nil {
		t.Fatal(err)
	}
	marker := `<img src=x onerror=alert(1)>`
	code, body := secBasic(t, http.MethodPut, base+"/wp-json/wc/v3/settings/general/woocommerce_price_decimal_sep", "admin", pass, `{"value":"`+marker+`"}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "rest_setting_value_invalid") {
		t.Fatalf("put: %d %s", code, body)
	}
	if v := srv.gooOptString("price_decimal_sep"); v != "." {
		t.Fatalf("stored %q instead of the previous separator", v)
	}
	// The sink escapes a value stored by any other path.
	if err := srv.gooSetOpts(ctx, map[string]any{"price_decimal_sep": marker}); err != nil {
		t.Fatal(err)
	}
	if got := string(srv.gooPrice(12.5)); strings.Contains(got, "<img") {
		t.Fatalf("price markup: %s", got)
	}
	if err := srv.gooSetOpts(ctx, map[string]any{"price_decimal_sep": ",", "price_thousand_sep": "&nbsp;"}); err != nil {
		t.Fatal(err)
	}
	if got := string(srv.gooPrice(1234.5)); !strings.Contains(got, "1&nbsp;234,50") {
		t.Fatalf("legitimate separators: %s", got)
	}
}

// The stock status is an enum: an unknown value is refused over REST, never stored by any write
// path, and never printed as markup in the products list.
func TestGooStockStatusAllowlist(t *testing.T) {
	base, c, srv := gooSite(t)
	ctx := context.Background()
	p := gooMakeSimple(t, srv, "Stock XSS", 5, nil)
	pass, _, err := srv.createAppPassword(ctx, 1, "Shop agent", "", "commerce")
	if err != nil {
		t.Fatal(err)
	}
	payload := `<img src=x onerror=alert(1)>`
	code, body := secBasic(t, http.MethodPut, base+"/wp-json/wc/v3/products/"+itoa64(p.ID), "admin", pass, `{"stock_status":"`+payload+`"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("put: %d %s", code, body)
	}
	if code, body = secBasic(t, http.MethodPut, base+"/wp-json/wc/v3/products/"+itoa64(p.ID), "admin", pass, `{"stock_status":"outofstock"}`); code != http.StatusOK {
		t.Fatalf("valid put: %d %s", code, body)
	}
	// A known value is accepted and stored.
	if code, body = secBasic(t, http.MethodPut, base+"/wp-json/wc/v3/products/"+itoa64(p.ID), "admin", pass, `{"stock_status":"onbackorder"}`); code != http.StatusOK {
		t.Fatalf("onbackorder put: %d %s", code, body)
	}
	if got, _ := srv.gooGetProduct(ctx, p.ID); got.StockStatus != "onbackorder" {
		t.Fatalf("stored after onbackorder: %q", got.StockStatus)
	}
	// An empty value and null are not keys of the enum either.
	for _, val := range []string{`""`, `null`} {
		if code, body = secBasic(t, http.MethodPut, base+"/wp-json/wc/v3/products/"+itoa64(p.ID), "admin", pass, `{"stock_status":`+val+`}`); code != http.StatusBadRequest {
			t.Errorf("stock_status %s: %d %s", val, code, body)
		}
		if got, _ := srv.gooGetProduct(ctx, p.ID); got.StockStatus != "onbackorder" {
			t.Errorf("stored after stock_status %s: %q", val, got.StockStatus)
		}
	}
	p.StockStatus = payload // e.g. the product editor or bulk edit
	if err := srv.gooSaveProduct(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	if p.StockStatus != "instock" {
		t.Fatalf("stored: %q", p.StockStatus)
	}
	if got := string(srv.gooStockHTML(ctx, &gooProduct{StockStatus: payload})); strings.Contains(got, "<img") {
		t.Fatalf("rendered: %s", got)
	}
	if _, list, _ := get(t, c, base+"/wp-admin/edit?post_type=product"); strings.Contains(list, payload) {
		t.Fatal("payload in the products list")
	}
}

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// gooPriceSepPut stores one price separator through the wc/v3 single-setting route.
func gooPriceSepPut(t *testing.T, base string, c *http.Client, hdr map[string]string, id, value string) gooResp {
	t.Helper()
	return gooReq(t, c, http.MethodPut, base+"/wp-json/wc/v3/settings/general/woocommerce_"+id, map[string]any{"value": value}, hdr)
}

// A price separator is a plain grouping mark: the wc/v3 route refuses every other value and keeps
// the stored separator, and keeps accepting the separators a store may use, space-like ones included.
func TestGooV3PriceSeparatorValues(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}
	ctx := context.Background()

	// Control: the value the defaults name is stored again.
	if r := gooPriceSepPut(t, base, anon, hdr, "price_decimal_sep", "."); r.Code != http.StatusOK || gooJS(r.Body, "value") != "." {
		t.Fatalf("decimal .: %d %s", r.Code, r.Raw)
	}
	if r := gooPriceSepPut(t, base, anon, hdr, "price_thousand_sep", ","); r.Code != http.StatusOK || gooJS(r.Body, "value") != "," {
		t.Fatalf("thousand ,: %d %s", r.Code, r.Raw)
	}

	refused := map[string][]string{
		"price_thousand_sep": {`<b data-x="1">`, "<b>", `"`, "\n", "1", "-", "+", "-\n", ",,,,", "&"},
		"price_decimal_sep":  {"", `"<b data-x="1">`, "<b>", `"`, "\n", "1", "-", "+", "-\n", ",,,,", "&", " ", "\u00a0", "\u202f", "'"},
	}
	current := map[string]string{"price_thousand_sep": ",", "price_decimal_sep": "."}
	for _, id := range []string{"price_thousand_sep", "price_decimal_sep"} {
		for _, v := range refused[id] {
			r := gooPriceSepPut(t, base, anon, hdr, id, v)
			if r.Code != http.StatusBadRequest || gooJS(r.Body, "code") != "rest_setting_value_invalid" {
				t.Errorf("%s = %q: %d %s", id, v, r.Code, r.Raw)
			}
			if got := srv.gooOptString(id); got != current[id] {
				t.Errorf("%s = %q was stored: %q", id, v, got)
			}
		}
	}

	accepted := map[string][]string{
		"price_thousand_sep": {"", " ", "\u00a0", "\u2009", "\u202f", ".", ",", "'", ",,,", ",,"},
		"price_decimal_sep":  {".", ",", "\u2009", ",,,", ",,"},
	}
	for _, id := range []string{"price_thousand_sep", "price_decimal_sep"} {
		for _, v := range accepted[id] {
			r := gooPriceSepPut(t, base, anon, hdr, id, v)
			if r.Code != http.StatusOK || gooJS(r.Body, "value") != v {
				t.Errorf("%s = %q: %d %s", id, v, r.Code, r.Raw)
			}
			if got := srv.gooOptString(id); got != v {
				t.Errorf("%s = %q stored as %q", id, v, got)
			}
		}
	}

	// The narrower decimal rule follows gooParseAmount: a space-like decimal separator is read as
	// grouping, so 1234<U+00A0>50 is 123450 instead of 1234.50.
	if err := srv.gooSetOpts(ctx, map[string]any{"price_decimal_sep": "\u00a0"}); err != nil {
		t.Fatal(err)
	}
	if f := srv.gooParseAmount("1234\u00a050"); f == nil || *f == 1234.5 {
		t.Fatalf("parse with U+00A0: %v", f)
	}
	if err := srv.gooSetOpts(ctx, map[string]any{"price_decimal_sep": "\u2009"}); err != nil {
		t.Fatal(err)
	}
	if f := srv.gooParseAmount("1234\u200950"); f == nil || *f != 1234.5 {
		t.Fatalf("parse with U+2009: %v", f)
	}
}

// Both wc/v3 batch routes report a refused separator per item and leave the stored value alone.
func TestGooV3PriceSeparatorBatchValues(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}
	ctx := context.Background()

	const marker = `<b data-x="1">`
	routes := []struct {
		path string
		item map[string]any
	}{
		{"/wp-json/wc/v3/settings/general/batch", map[string]any{"id": "woocommerce_price_decimal_sep", "value": marker}},
		{"/wp-json/wc/v3/settings/batch", map[string]any{"id": "woocommerce_price_decimal_sep", "group_id": "general", "value": marker}},
	}
	for _, rt := range routes {
		if err := srv.gooSetOpts(ctx, map[string]any{"price_decimal_sep": "."}); err != nil {
			t.Fatal(err)
		}
		r := gooReq(t, anon, http.MethodPost, base+rt.path, map[string]any{"update": []any{rt.item}}, hdr)
		if r.Code != http.StatusOK || gooJS(r.Body, "update", 0, "error", "code") != "rest_setting_value_invalid" {
			t.Errorf("%s: %d %s", rt.path, r.Code, r.Raw)
		}
		if got := srv.gooOptString("price_decimal_sep"); got != "." {
			t.Errorf("%s stored %q", rt.path, got)
		}

		// Control: an ordinary separator is stored and reported without an error.
		rt.item["value"] = ","
		r = gooReq(t, anon, http.MethodPost, base+rt.path, map[string]any{"update": []any{rt.item}}, hdr)
		first, _ := gooJ(r.Body, "update", 0).(map[string]any)
		if r.Code != http.StatusOK || first["value"] != "," {
			t.Errorf("%s: %d %s", rt.path, r.Code, r.Raw)
		}
		if _, has := first["error"]; has {
			t.Errorf("%s reported an error for ,: %s", rt.path, r.Raw)
		}
		if got := srv.gooOptString("price_decimal_sep"); got != "," {
			t.Errorf("%s stored %q", rt.path, got)
		}
	}
}

// gooGeneralSettingsForm is the whole General tab as the page renders it, with the two separators
// and the city replaced.
func gooGeneralSettingsForm(nonce, thousand, decimal, city string) url.Values {
	return url.Values{
		"_wpnonce":                             {nonce},
		"woocommerce_store_address":            {"1 Main St"},
		"woocommerce_store_city":               {city},
		"woocommerce_default_country":          {"US:CA"},
		"woocommerce_store_postcode":           {"90210"},
		"woocommerce_allowed_countries":        {"all"},
		"woocommerce_ship_to_countries":        {""},
		"woocommerce_default_customer_address": {"base"},
		"woocommerce_enable_coupons":           {"1"},
		"woocommerce_currency":                 {"USD"},
		"woocommerce_currency_pos":             {"left"},
		"woocommerce_price_thousand_sep":       {thousand},
		"woocommerce_price_decimal_sep":        {decimal},
		"woocommerce_price_num_decimals":       {"2"},
	}
}

// The settings form keeps a space-like separator as the character the store owner typed, refuses a
// value that is not a plain separator, and stores nothing of a section that contains one.
func TestGooSettingsPriceSeparatorValues(t *testing.T) {
	base, c, srv := gooSite(t)
	page := base + "/wp-admin/goocommerce?page=settings&tab=general"
	send := func(thousand, decimal, city string) (int, string, string) {
		t.Helper()
		body := gooStoreGet(t, c, page)
		return post(t, c, page, gooGeneralSettingsForm(formNonce(t, body), thousand, decimal, city))
	}

	if code, out, loc := send("\u00a0", "\u2009", "Austin"); code != http.StatusFound || strings.Contains(loc, "goo-error=") {
		t.Fatalf("general settings: %d %s %s", code, loc, out)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "\u00a0" {
		t.Errorf("thousand separator stored as %q", got)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "\u2009" {
		t.Errorf("decimal separator stored as %q", got)
	}
	if got := srv.gooOptString("store_city"); got != "Austin" {
		t.Errorf("city stored as %q", got)
	}

	// A refused value saves nothing: neither the separator nor any other field of the section.
	code, _, loc := send("\u00a0", "<b>", "Changed City")
	if code != http.StatusFound || !strings.Contains(loc, "goo-error=") {
		t.Fatalf("refused decimal separator: %d %s", code, loc)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "\u2009" {
		t.Errorf("decimal separator stored as %q after a refused value", got)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "\u00a0" {
		t.Errorf("thousand separator stored as %q after a refused value", got)
	}
	if got := srv.gooOptString("store_city"); got != "Austin" {
		t.Errorf("city stored as %q after a refused value", got)
	}

	// The other text fields keep trimming.
	if code, out, loc := send("\u00a0", "\u2009", " x "); code != http.StatusFound || strings.Contains(loc, "goo-error=") {
		t.Fatalf("city with spaces: %d %s %s", code, loc, out)
	}
	if got := srv.gooOptString("store_city"); got != "x" {
		t.Errorf("city stored as %q", got)
	}
}

// A demo may only set the separators to a plain separator, and a refused demo stores nothing.
func TestGooDemoPriceSeparatorValues(t *testing.T) {
	_, _, srv := gooSite(t)
	ctx := context.Background()
	if err := srv.gooSetOpts(ctx, map[string]any{"price_thousand_sep": ",", "price_decimal_sep": "."}); err != nil {
		t.Fatal(err)
	}

	bad := json.RawMessage(`{"settings":{"price_decimal_sep":"<b data-x=\"1\">"}}`)
	const want = "goocommerce.settings.price_decimal_sep is not a plain separator"
	if problems := gooValidateDemo(bad, nil); !strings.Contains(strings.Join(problems, "\n"), want) {
		t.Errorf("validation: %v", problems)
	}
	if _, err := srv.gooImportDemo(ctx, 1, "sep-demo", bad, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("import: %v", err)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "." {
		t.Errorf("decimal separator stored as %q", got)
	}
	if v := srv.settings.Get(gooOptPrefix + "demo_prev_sep-demo"); v != nil {
		t.Errorf("demo_prev_sep-demo was written: %v", v)
	}

	// The decimal separator may not be empty, and a JSON null is the same value.
	for _, raw := range []string{`{"settings":{"price_decimal_sep":""}}`, `{"settings":{"price_decimal_sep":null}}`} {
		msg := json.RawMessage(raw)
		if problems := gooValidateDemo(msg, nil); !strings.Contains(strings.Join(problems, "\n"), want) {
			t.Errorf("empty decimal validation: %v", problems)
		}
		if _, err := srv.gooImportDemo(ctx, 1, "sep-empty", msg, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("empty decimal import: %v", err)
		}
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "." {
		t.Errorf("decimal separator stored as %q", got)
	}

	// A space-like decimal separator is read as grouping, so the demo may not set it either.
	space := json.RawMessage(`{"settings":{"price_decimal_sep":"\u00a0"}}`)
	if problems := gooValidateDemo(space, nil); !strings.Contains(strings.Join(problems, "\n"), want) {
		t.Errorf("space-like decimal validation: %v", problems)
	}
	if _, err := srv.gooImportDemo(ctx, 1, "sep-space", space, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("space-like decimal import: %v", err)
	}

	// The separators a store may use are accepted and stored as given.
	ok := json.RawMessage(`{"settings":{"price_thousand_sep":"\u00a0","price_decimal_sep":"\u2009"}}`)
	if problems := gooValidateDemo(ok, nil); len(problems) != 0 {
		t.Errorf("validation of accepted separators: %v", problems)
	}
	if _, err := srv.gooImportDemo(ctx, 1, "sep-ok", ok, nil); err != nil {
		t.Fatalf("import of accepted separators: %v", err)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "\u00a0" {
		t.Errorf("thousand separator stored as %q", got)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "\u2009" {
		t.Errorf("decimal separator stored as %q", got)
	}

	// The entity spellings of a space are accepted for the thousand separator and stored as typed,
	// and refused for the decimal separator like every other spelling of a space.
	entity := json.RawMessage(`{"settings":{"price_thousand_sep":"&nbsp;","price_decimal_sep":"."}}`)
	if problems := gooValidateDemo(entity, nil); len(problems) != 0 {
		t.Errorf("entity thousand validation: %v", problems)
	}
	if _, err := srv.gooImportDemo(ctx, 1, "sep-entity", entity, nil); err != nil {
		t.Fatalf("entity thousand import: %v", err)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "&nbsp;" {
		t.Errorf("thousand separator stored as %q", got)
	}
	entityDec := json.RawMessage(`{"settings":{"price_decimal_sep":"&nbsp;"}}`)
	if problems := gooValidateDemo(entityDec, nil); !strings.Contains(strings.Join(problems, "\n"), want) {
		t.Errorf("entity decimal validation: %v", problems)
	}
	if _, err := srv.gooImportDemo(ctx, 1, "sep-entity-dec", entityDec, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("entity decimal import: %v", err)
	}
}

// The decimal separator is required (an empty one leaves the fraction out of every price) and a
// space may be written as the entity spellings upstream stores, for the thousand separator only.
func TestGooV3PriceSeparatorSpellings(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}

	// The decimal separator may not be empty, and a JSON null is that same value.
	for _, body := range []map[string]any{{"value": ""}, {"value": nil}} {
		r := gooReq(t, anon, http.MethodPut, base+"/wp-json/wc/v3/settings/general/woocommerce_price_decimal_sep", body, hdr)
		if r.Code != http.StatusBadRequest || gooJS(r.Body, "code") != "rest_setting_value_invalid" {
			t.Errorf("decimal %#v: %d %s", body["value"], r.Code, r.Raw)
		}
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "." {
		t.Errorf("decimal separator stored as %q", got)
	}

	// The thousand separator may be empty: there is no grouping then.
	if r := gooPriceSepPut(t, base, anon, hdr, "price_thousand_sep", ""); r.Code != http.StatusOK {
		t.Errorf("thousand empty: %d %s", r.Code, r.Raw)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "" {
		t.Errorf("thousand separator stored as %q", got)
	}

	entities := []string{"&nbsp;", "&#160;", "&#xa0;", "&thinsp;", "&#8201;", "&#x2009;", "&#8239;", "&#x202f;"}
	for _, v := range entities {
		if r := gooPriceSepPut(t, base, anon, hdr, "price_thousand_sep", v); r.Code != http.StatusOK {
			t.Errorf("thousand %q: %d %s", v, r.Code, r.Raw)
		}
		if got := srv.gooOptString("price_thousand_sep"); got != v {
			t.Errorf("thousand %q stored as %q", v, got)
		}
		// gooParseAmountSep removes a space before it maps the decimal mark, so a decimal
		// separator may not be spelled as an entity.
		if r := gooPriceSepPut(t, base, anon, hdr, "price_decimal_sep", v); r.Code != http.StatusBadRequest || gooJS(r.Body, "code") != "rest_setting_value_invalid" {
			t.Errorf("decimal %q: %d %s", v, r.Code, r.Raw)
		}
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "." {
		t.Errorf("decimal separator stored as %q", got)
	}

	// Every other value that spells a character with "&" is still refused.
	for _, v := range []string{"&amp;", "&lt;b&gt;", "&nbsp;x", "&nbsp", "&NBSP;"} {
		for _, id := range []string{"price_thousand_sep", "price_decimal_sep"} {
			if r := gooPriceSepPut(t, base, anon, hdr, id, v); r.Code != http.StatusBadRequest || gooJS(r.Body, "code") != "rest_setting_value_invalid" {
				t.Errorf("%s = %q: %d %s", id, v, r.Code, r.Raw)
			}
		}
	}
}

// A value that is already stored (a legacy or an imported one) never blocks a save of the settings
// form; the rule applies to a value that changes.
func TestGooSettingsPriceSeparatorUnchanged(t *testing.T) {
	base, c, srv := gooSite(t)
	ctx := context.Background()
	page := base + "/wp-admin/goocommerce?page=settings&tab=general"
	if err := srv.gooSetOpts(ctx, map[string]any{"price_thousand_sep": "<b>", "price_decimal_sep": "1"}); err != nil {
		t.Fatal(err)
	}
	send := func(thousand, decimal, city string) (int, string) {
		t.Helper()
		code, _, loc := post(t, c, page, gooGeneralSettingsForm(formNonce(t, gooStoreGet(t, c, page)), thousand, decimal, city))
		return code, loc
	}

	// The posted separators are the stored ones: the section is saved, the city with it.
	code, loc := send("<b>", "1", "Legacy City")
	if code != http.StatusFound || strings.Contains(loc, "goo-error=") {
		t.Fatalf("save with the stored separators: %d %s", code, loc)
	}
	if got := srv.gooOptString("store_city"); got != "Legacy City" {
		t.Errorf("city stored as %q", got)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "<b>" {
		t.Errorf("thousand separator stored as %q", got)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "1" {
		t.Errorf("decimal separator stored as %q", got)
	}

	// A changed value is checked: an invalid thousand separator refuses the whole section.
	code, loc = send("<i>", "1", "Other City")
	if code != http.StatusFound || !strings.Contains(loc, "goo-error=") {
		t.Fatalf("changed thousand separator: %d %s", code, loc)
	}
	if got := srv.gooOptString("store_city"); got != "Legacy City" {
		t.Errorf("city stored as %q after a refused value", got)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "<b>" {
		t.Errorf("thousand separator stored as %q after a refused value", got)
	}

	// So is an empty decimal separator.
	code, loc = send("<b>", "", "Other City")
	if code != http.StatusFound || !strings.Contains(loc, "goo-error=") {
		t.Fatalf("empty decimal separator: %d %s", code, loc)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "1" {
		t.Errorf("decimal separator stored as %q after a refused value", got)
	}
	if got := srv.gooOptString("store_city"); got != "Legacy City" {
		t.Errorf("city stored as %q after a refused value", got)
	}
}

// The wc/v3 route accepts the stored value of a separator unchanged, as the settings form does.
func TestGooV3PriceSeparatorUnchanged(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}
	ctx := context.Background()
	if err := srv.gooSetOpts(ctx, map[string]any{"price_thousand_sep": "<b>", "price_decimal_sep": "1"}); err != nil {
		t.Fatal(err)
	}

	for id, v := range map[string]string{"price_decimal_sep": "1", "price_thousand_sep": "<b>"} {
		if r := gooPriceSepPut(t, base, anon, hdr, id, v); r.Code != http.StatusOK {
			t.Errorf("%s = %q: %d %s", id, v, r.Code, r.Raw)
		}
		if got := srv.gooOptString(id); got != v {
			t.Errorf("%s stored as %q", id, got)
		}
	}

	// A different invalid value is still refused and keeps the stored one.
	for id, v := range map[string]string{"price_decimal_sep": "12", "price_thousand_sep": "<i>"} {
		if r := gooPriceSepPut(t, base, anon, hdr, id, v); r.Code != http.StatusBadRequest {
			t.Errorf("%s = %q: %d %s", id, v, r.Code, r.Raw)
		}
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "1" {
		t.Errorf("decimal separator stored as %q", got)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "<b>" {
		t.Errorf("thousand separator stored as %q", got)
	}
}

package server

import (
	"bytes"
	"context"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// gooStorePriceSeparators stores the store's thousand and decimal separators.
func gooStorePriceSeparators(t *testing.T, srv *Server, thousand, decimal string) {
	t.Helper()
	if err := srv.gooSetOpts(context.Background(), map[string]any{"price_thousand_sep": thousand, "price_decimal_sep": decimal}); err != nil {
		t.Fatal(err)
	}
}

// The price formatter is shared by wc_price() and by the plain-text outputs (e-mails, PDFs, order
// notes, CSV): the plain formatter keeps the separators exactly as the store typed them, and the
// price markup escapes the number once.
func TestGooPricePlainSeparatorsStayPlain(t *testing.T) {
	_, _, srv := gooSite(t)
	gooStorePriceSeparators(t, srv, "'", ".")
	if got := srv.gooNumberFormat(1234.5, 2); got != "1'234.50" {
		t.Errorf("number format: %q", got)
	}
	plain := srv.gooPricePlain(1234.5, srv.gooCurrency())
	if plain != "$1'234.50" {
		t.Errorf("plain price: %q", plain)
	}
	if strings.Contains(plain, "&#39;") || strings.Contains(plain, "&amp;") {
		t.Errorf("plain price carries entities: %q", plain)
	}
	markup := string(srv.gooPrice(1234.5))
	if !strings.Contains(markup, "1&#39;234.50") {
		t.Errorf("price markup does not escape the separator: %s", markup)
	}
	if strings.Contains(markup, "1'234.50") || strings.Contains(markup, "&amp;#39;") {
		t.Errorf("price markup: %s", markup)
	}
}

// The admin products list escapes the sale and range cells once: the stored thousand separator
// shows as an apostrophe, never as the text of an entity.
func TestGooPriceSeparatorAdminProductList(t *testing.T) {
	base, c, srv := gooSite(t)
	ctx := context.Background()
	gooStorePriceSeparators(t, srv, "'", ".")
	gooMakeSimple(t, srv, "Sale Chair", 2000, func(p *gooProduct) { p.SalePrice = gooFloatPtr(1000) })
	parent := gooNewProduct(gooTypeVariable)
	parent.Name = "Range Lamp"
	parent.Attributes = []gooProductAttr{{Taxonomy: "pa_color", Options: []string{"red", "blue"}, Visible: true, Variation: true}}
	if err := srv.gooSaveProduct(ctx, parent, 1); err != nil {
		t.Fatal(err)
	}
	for i, col := range []string{"red", "blue"} {
		v := gooNewProduct(gooTypeVariation)
		v.ParentID, v.Name, v.RegularPrice = parent.ID, "Range Lamp - "+col, gooFloatPtr(float64(1000+1000*i))
		v.VariationAttrs = map[string]string{"pa_color": col}
		if err := srv.gooSaveProduct(ctx, v, 1); err != nil {
			t.Fatal(err)
		}
	}
	code, body, _ := get(t, c, base+"/wp-admin/edit?post_type=product")
	if code != http.StatusOK {
		t.Fatalf("products list: %d %.300s", code, body)
	}
	if !strings.Contains(body, "Sale Chair") || !strings.Contains(body, "Range Lamp") {
		t.Fatal("the products list does not show both products")
	}
	for _, want := range []string{"1&#39;000.00", "2&#39;000.00"} {
		if !strings.Contains(body, want) {
			t.Errorf("products list lacks %q", want)
		}
	}
	if strings.Contains(body, "&amp;#39;") {
		t.Error("the products list escapes the separator twice")
	}
	if !strings.Contains(html.UnescapeString(body), "1'000.00") {
		t.Error("the products list does not show the plain price text")
	}
}

// The storefront price markup escapes the plain price it appends: with the apostrophe separator
// the screen-reader texts carry the same text as the visible price.
func TestGooPriceSeparatorFrontPriceMarkup(t *testing.T) {
	base, _, srv := gooSite(t)
	gooStorePriceSeparators(t, srv, "'", ".")
	sale := srv.gooSaleHTML(2000, 1000)
	for _, want := range []string{"$1&#39;000.00", "$2&#39;000.00"} {
		if !strings.Contains(sale, want) {
			t.Errorf("sale price markup lacks %q: %.120s", want, sale)
		}
	}
	rang := srv.gooFormatPriceRange(1000, 2000)
	for _, want := range []string{"$1&#39;000.00", "$2&#39;000.00"} {
		if !strings.Contains(rang, want) {
			t.Errorf("price range markup lacks %q: %.120s", want, rang)
		}
	}
	if strings.Contains(sale+rang, "&amp;") {
		t.Error("the sale and range markup escapes the separator twice")
	}
	gooMakeSimple(t, srv, "Sale Chair", 2000, func(p *gooProduct) { p.SalePrice = gooFloatPtr(1000) })
	_, body, _ := get(t, gooFrontClient(), base+"/shop/")
	if !strings.Contains(body, "$1&#39;000.00") {
		t.Error("the shop page does not show the escaped sale price")
	}
	if strings.Contains(body, "&amp;#39;") {
		t.Error("the shop page escapes the separator twice")
	}
}

// The coupon minimum and maximum spend messages are markup: the amount is escaped where the
// message is built, once.
func TestGooPriceSeparatorCouponNotice(t *testing.T) {
	_, _, srv := gooSite(t)
	ctx := context.Background()
	gooStorePriceSeparators(t, srv, "'", ".")
	p := gooMakeSimple(t, srv, "Mug", 10, nil)
	if err := srv.gooSaveCoupon(ctx, &gooCoupon{Code: "min1000", DiscountType: "percent", Amount: 50, MinimumAmount: gooFloatPtr(1000)}); err != nil {
		t.Fatal(err)
	}
	cart := srv.gooCartFor(gooTestCtx())
	if _, err := cart.Add(ctx, p.ID, 1, 0, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	err := cart.ApplyCoupon(ctx, "min1000")
	if err == nil || !strings.Contains(err.Error(), "minimum spend") {
		t.Fatalf("coupon: %v", err)
	}
	const want = "$1&#39;000.00"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("coupon message %q lacks the escaped amount %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "&amp;") {
		t.Errorf("coupon message escapes the amount twice: %q", err.Error())
	}
	if notice := gooNoticesMarkup([]string{err.Error()}, nil, nil); !strings.Contains(notice, want) || strings.Contains(notice, "&amp;") {
		t.Errorf("cart notice: %s", notice)
	}
}

// A thousand separator stored as the text of a non-breaking space keeps rendering a space: the
// storefront sale and range texts and the coupon spend message keep the separator as stored, and the
// installment option label carries the same non-breaking space character.
func TestGooPriceSeparatorStoredAsSpaceEntity(t *testing.T) {
	_, _, srv := gooSite(t)
	ctx := context.Background()
	gooStorePriceSeparators(t, srv, "&nbsp;", ".")
	for _, markup := range []string{srv.gooSaleHTML(2000, 1000), srv.gooFormatPriceRange(1000, 2000)} {
		for _, want := range []string{"$1&nbsp;000.00", "$2&nbsp;000.00"} {
			if !strings.Contains(markup, want) {
				t.Errorf("storefront price markup lacks %q: %.120s", want, markup)
			}
		}
		if strings.Contains(markup, "&amp;nbsp;") {
			t.Errorf("storefront price markup escapes the separator twice: %.120s", markup)
		}
	}
	p := gooMakeSimple(t, srv, "Mug", 10, nil)
	if err := srv.gooSaveCoupon(ctx, &gooCoupon{Code: "min1000", DiscountType: "percent", Amount: 50, MinimumAmount: gooFloatPtr(1000)}); err != nil {
		t.Fatal(err)
	}
	cart := srv.gooCartFor(gooTestCtx())
	if _, err := cart.Add(ctx, p.ID, 1, 0, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	err := cart.ApplyCoupon(ctx, "min1000")
	if err == nil || !strings.Contains(err.Error(), "minimum spend") {
		t.Fatalf("coupon: %v", err)
	}
	if !strings.Contains(err.Error(), "$1&nbsp;000.00") || strings.Contains(err.Error(), "&amp;nbsp;") {
		t.Errorf("coupon message: %q", err.Error())
	}
	if notice := gooNoticesMarkup([]string{err.Error()}, nil, nil); !strings.Contains(notice, "$1&nbsp;000.00") || strings.Contains(notice, "&amp;nbsp;") {
		t.Errorf("cart notice: %s", notice)
	}
	_, g := gooFakeBankRegister(t, srv, "2:0", "")
	lamp := gooMakeSimple(t, srv, "Lamp", 1000, nil)
	c := gooTestCtx()
	if _, err := srv.gooCartFor(c).Add(ctx, lamp.ID, 1, 0, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	sel := g.installmentSelect(srv, c)
	if !strings.Contains(sel, "1\u00a0000.00") {
		t.Errorf("installment option label does not show the non-breaking separator: %.160s", sel)
	}
	if strings.Contains(sel, "&amp;nbsp;") {
		t.Errorf("installment option label escapes the separator twice: %.160s", sel)
	}
}

// The plain-text parts of the order e-mail and the PDF invoice show the separators as typed.
func TestGooPriceSeparatorPlainEmailAndInvoice(t *testing.T) {
	_, _, srv := gooSite(t)
	ctx := context.Background()
	gooStorePriceSeparators(t, srv, "'", ".")
	o := &gooOrder{Status: "completed", Currency: srv.gooCurrency(), PaymentMethod: "bacs", PaymentMethodTitle: "Direct bank transfer",
		Billing: map[string]string{"first_name": "Ayse", "last_name": "Yilmaz", "email": "ayse@example.test"}, Meta: map[string]any{}}
	o.Items = append(o.Items, &gooOrderItem{Type: "line_item", Name: "Lamp", Quantity: 1, Subtotal: 1234.5, Total: 1234.5, Meta: map[string]any{}})
	o.Total = 1234.5
	if err := srv.gooSaveOrder(ctx, o, true); err != nil {
		t.Fatal(err)
	}
	_, plain := srv.gooEmailOrderDetails(ctx, o, false, nil)
	if !strings.Contains(plain, "$1'234.50") {
		t.Errorf("plain e-mail lacks the plain price: %q", plain)
	}
	if strings.Contains(plain, "&#39;") {
		t.Errorf("plain e-mail carries an entity: %q", plain)
	}
	gooExtSwitch(t, srv, gooPDFKey, true)
	data, err := srv.gooPDFRender(ctx, "invoice", []*gooOrder{o})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("$1'234.50")) {
		t.Error("the invoice does not show the plain price")
	}
	if bytes.Contains(data, []byte("&#39;")) {
		t.Error("the invoice carries an entity")
	}
}

// A separator stored by a path that does not pass the settings screen (an import, a restore) is
// escaped where the price becomes markup; the plain formatter keeps the stored string.
func TestGooPriceSeparatorMarkupEscaped(t *testing.T) {
	_, _, srv := gooSite(t)
	gooStorePriceSeparators(t, srv, ",", `<b data-x="1">`)
	markup := string(srv.gooPrice(1234.5))
	if strings.Contains(markup, "<b data-x") {
		t.Fatalf("price markup: %s", markup)
	}
	if !strings.Contains(markup, "&lt;b data-x=&#34;1&#34;&gt;") {
		t.Errorf("price markup does not escape the number: %s", markup)
	}
	if plain := srv.gooPricePlain(1234.5, srv.gooCurrency()); !strings.Contains(plain, `<b data-x="1">`) {
		t.Errorf("plain price: %q", plain)
	}
}

// Showing a stored separator does not rewrite the option: the settings screen and the REST
// response return the value as stored.
func TestGooPriceSeparatorStoredValueUnchanged(t *testing.T) {
	base, c, srv := gooSite(t)
	gooStorePriceSeparators(t, srv, "'", ".")
	_ = string(srv.gooPrice(1234.5))
	rc := newRESTClient(t, c, base)
	code, obj, _, _ := rc.do(http.MethodGet, "/wc/v3/settings/general/woocommerce_price_thousand_sep", nil)
	if code != http.StatusOK {
		t.Fatalf("settings read: %d", code)
	}
	if got := gooStr(obj["value"]); got != "'" {
		t.Errorf("settings response value: %q", got)
	}
	code, body, _ := get(t, c, base+"/wp-admin/goocommerce?page=settings&tab=general")
	if code != http.StatusOK {
		t.Fatalf("settings screen: %d", code)
	}
	input := regexp.MustCompile(`name="woocommerce_price_thousand_sep"[^>]*>`).FindString(body)
	m := regexp.MustCompile(`value="([^"]*)"`).FindStringSubmatch(input)
	if m == nil || html.UnescapeString(m[1]) != "'" {
		t.Errorf("the settings screen does not show the stored separator: %q", input)
	}
	if got := srv.gooOptString("price_thousand_sep"); got != "'" {
		t.Errorf("the settings screen rewrote the option: %q", got)
	}
	if got := srv.gooOptString("price_decimal_sep"); got != "." {
		t.Errorf("the settings screen rewrote the decimal separator: %q", got)
	}
}

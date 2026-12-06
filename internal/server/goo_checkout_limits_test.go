package server

import (
	"strings"
	"testing"
)

// Checkout text fields are cut (gooClip) before they reach the session, the order and the customer's
// meta: a multi-megabyte address line or note is not stored whole. Runes are never split.
func TestGooCheckoutFieldLimits(t *testing.T) {
	if got := gooClip("şğüİ", 2); got != "şğ" {
		t.Errorf("gooClip runes = %q", got)
	}
	if got := gooClip("abc", 5); got != "abc" {
		t.Errorf("gooClip short = %q", got)
	}
	huge := strings.Repeat("x", 1<<20)
	d := gooPostedCheckout(map[string][]string{
		"billing_address_1": {huge}, "order_comments": {huge}, "billing_first_name": {"  Ada  "},
		"shipping_method[0]": {huge},
	})
	if n := len(d.Fields["billing_address_1"]); n != gooFieldMax {
		t.Errorf("address line kept %d bytes, want %d", n, gooFieldMax)
	}
	if n := len(d.OrderComments); n != gooCommentMax {
		t.Errorf("order note kept %d bytes, want %d", n, gooCommentMax)
	}
	if d.Fields["billing_first_name"] != "Ada" {
		t.Errorf("first name = %q", d.Fields["billing_first_name"])
	}
	for _, v := range d.ShippingMethods {
		if len(v) > gooFieldMax {
			t.Errorf("shipping method kept %d bytes", len(v))
		}
	}
}

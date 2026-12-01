package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

// gooStoredStockStatus is the stock status a product row holds after a request.
func gooStoredStockStatus(t *testing.T, srv *Server, id int64) string {
	t.Helper()
	p, err := srv.gooGetProduct(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p.StockStatus
}

// gooStockProduct creates a simple product with the given stock status over wc/v3 and returns its id.
func gooStockProduct(t *testing.T, base string, hdr map[string]string, status string) int64 {
	t.Helper()
	r := gooReq(t, &http.Client{}, "POST", base+"/wp-json/wc/v3/products",
		map[string]any{"name": "Stock status product", "type": "simple", "stock_status": status}, hdr)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Raw)
	}
	return int64(gooInt(gooJ(r.Body, "id")))
}

// A wc/v3 write whose stock_status is empty or null is refused: the status is an enum, the stored
// value keeps its previous setting, and the client has to send a known status or omit the field.
func TestGooV3StockStatusRejectsEmptyValue(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}
	id := gooStockProduct(t, base, hdr, "outofstock")

	cases := []struct {
		name string
		body map[string]any
	}{
		{"empty string", map[string]any{"stock_status": ""}},
		{"null", map[string]any{"stock_status": nil}},
	}
	for _, tc := range cases {
		r := gooReq(t, anon, "PUT", fmt.Sprintf("%s/wp-json/wc/v3/products/%d", base, id), tc.body, hdr)
		if r.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", tc.name, r.Code, r.Raw)
			continue
		}
		if code := gooJS(r.Body, "code"); code != "rest_invalid_param" {
			t.Errorf("%s: code %q", tc.name, code)
		}
		if msg := gooJS(r.Body, "message"); msg != "Invalid parameter(s): stock_status" {
			t.Errorf("%s: message %q", tc.name, msg)
		}
		if got := gooStoredStockStatus(t, srv, id); got != "outofstock" {
			t.Errorf("%s: stored %q, want outofstock", tc.name, got)
		}
	}
}

// A body without stock_status neither changes nor refuses the request.
func TestGooV3StockStatusOmittedKeepsValue(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}
	id := gooStockProduct(t, base, hdr, "outofstock")

	r := gooReq(t, anon, "PUT", fmt.Sprintf("%s/wp-json/wc/v3/products/%d", base, id), map[string]any{"name": "Yeni ad"}, hdr)
	if r.Code != http.StatusOK {
		t.Fatalf("update without the field: %d %s", r.Code, r.Raw)
	}
	if name := gooJS(r.Body, "name"); name != "Yeni ad" {
		t.Errorf("name %q", name)
	}
	if got := gooStoredStockStatus(t, srv, id); got != "outofstock" {
		t.Errorf("stored %q, want outofstock", got)
	}
}

// A batch update item with an empty stock_status carries the error for that item; the request
// itself still answers 200 and the product keeps its value.
func TestGooV3StockStatusBatchRejectsEmptyValue(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}
	id := gooStockProduct(t, base, hdr, "outofstock")

	r := gooReq(t, anon, "POST", base+"/wp-json/wc/v3/products/batch",
		map[string]any{"update": []any{map[string]any{"id": id, "stock_status": ""}}}, hdr)
	if r.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", r.Code, r.Raw)
	}
	if code := gooJS(r.Body, "update", 0, "error", "code"); code != "rest_invalid_param" {
		t.Errorf("update item code %q: %s", code, r.Raw)
	}
	if got := gooStoredStockStatus(t, srv, id); got != "outofstock" {
		t.Errorf("stored %q, want outofstock", got)
	}
}

// The variable product's variation route shares the same preparation, so an empty stock_status is
// refused there too and the variation keeps its value.
func TestGooV3VariationStockStatusRejectsEmptyValue(t *testing.T) {
	base, c, srv := gooSite(t)
	hdr := gooCommerceToken(t, base, c)
	anon := &http.Client{}

	parent := gooReq(t, anon, "POST", base+"/wp-json/wc/v3/products", map[string]any{"name": "Sized", "type": "variable"}, hdr)
	if parent.Code != http.StatusCreated {
		t.Fatalf("create variable product: %d %s", parent.Code, parent.Raw)
	}
	pid := int64(gooInt(gooJ(parent.Body, "id")))
	variation := gooReq(t, anon, "POST", fmt.Sprintf("%s/wp-json/wc/v3/products/%d/variations", base, pid),
		map[string]any{"regular_price": "3", "stock_status": "instock"}, hdr)
	if variation.Code != http.StatusCreated {
		t.Fatalf("create variation: %d %s", variation.Code, variation.Raw)
	}
	vid := int64(gooInt(gooJ(variation.Body, "id")))

	r := gooReq(t, anon, "PUT", fmt.Sprintf("%s/wp-json/wc/v3/products/%d/variations/%d", base, pid, vid),
		map[string]any{"stock_status": ""}, hdr)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("variation update: %d %s", r.Code, r.Raw)
	}
	if code := gooJS(r.Body, "code"); code != "rest_invalid_param" {
		t.Errorf("code %q", code)
	}
	if got := gooStoredStockStatus(t, srv, vid); got != "instock" {
		t.Errorf("stored %q, want instock", got)
	}
}

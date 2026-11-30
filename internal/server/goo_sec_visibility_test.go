package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Quick View applies the single product page's rules: a password-protected product's short
// description needs the password, and a product Memberships hides ("view") answers 404.
func TestGooQuickViewProtectedAndMembers(t *testing.T) {
	_, _, srv := gooSite(t)
	ctx := context.Background()
	gooExtSwitch(t, srv, gooQVKey, true)
	open := gooMakeSimple(t, srv, "Open Shirt", 20, nil)
	locked := gooMakeSimple(t, srv, "Locked Shirt", 30, nil)
	vip := gooMakeSimple(t, srv, "VIP Shirt", 40, nil)
	for id, ex := range map[int64]string{open.ID: "QV-OPEN-SHORT", locked.ID: "QV-LOCKED-SHORT", vip.ID: "QV-VIP-SHORT"} {
		if _, err := srv.store.Pool.Exec(ctx, `UPDATE posts SET excerpt = $2 WHERE id = $1`, id, ex); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := srv.store.Pool.Exec(ctx, `UPDATE posts SET password = 'pw' WHERE id = $1`, locked.ID); err != nil {
		t.Fatal(err)
	}
	plan := &gooMembershipPlan{Name: "VIP", AccessMethod: "manual", AccessLength: "unlimited", Rules: gmemRules{ProductIDs: []int64{vip.ID}, ProductRestrict: "view"}}
	if err := srv.gmemSavePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	gxaOn(t, srv, gmemKey, true)
	qv := func(id int64) (int, string) {
		c, rec := gooXCRequest("GET", "/?goo-ajax=quick_view&product_id="+itoa64(id), nil, nil, nil)
		gooXCRoute(srv, c)
		return rec.Code, rec.Body.String()
	}
	if code, b := qv(open.ID); code != http.StatusOK || !strings.Contains(b, "QV-OPEN-SHORT") {
		t.Fatalf("control: open product quick view: %d", code)
	}
	if _, b := qv(locked.ID); strings.Contains(b, "QV-LOCKED-SHORT") {
		t.Error("quick view prints a password-protected product's short description")
	}
	gxaSetExt(t, srv, gmemKey, map[string]any{"show_excerpts": false})
	if _, b := qv(vip.ID); strings.Contains(b, "QV-VIP-SHORT") {
		t.Error("quick view prints a view-restricted product's short description (show excerpts off)")
	}
	if err := srv.gooSetOpts(ctx, map[string]any{"ext_" + gmemKey + "_settings": map[string]any{"restriction_mode": "hide"}}); err != nil {
		t.Fatal(err)
	}
	if code, _ := qv(vip.ID); code != http.StatusNotFound {
		t.Errorf("quick view serves a product Memberships hides (hide mode): %d", code)
	}
}

// The Store API does not serve the variations of a draft product, singly or listed.
func TestGooStoreAPIDraftParentVariations(t *testing.T) {
	base, _, srv := gooSite(t)
	ctx := context.Background()
	mk := func(name, status string) int64 {
		p := gooNewProduct(gooTypeVariable)
		p.Name = name
		p.Status = status
		p.Attributes = []gooProductAttr{{Name: "Size", Options: []string{"S"}, Visible: true, Variation: true}}
		if err := srv.gooSaveProduct(ctx, p, 1); err != nil {
			t.Fatal(err)
		}
		v := gooNewProduct(gooTypeVariation)
		v.ParentID, v.Name, v.RegularPrice, v.SKU = p.ID, name+" - S", gooFloatPtr(12), strings.ReplaceAll(name, " ", "-")+"-SKU"
		v.VariationAttrs = map[string]string{"size": "S"}
		if err := srv.gooSaveProduct(ctx, v, 1); err != nil {
			t.Fatal(err)
		}
		return v.ID
	}
	live := mk("Live Tee", "publish")
	hidden := mk("Unreleased Tee", "draft")
	anon := func(path string) (int, string) {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := anon("/wp-json/wc/store/v1/products/" + itoa64(live)); code != http.StatusOK {
		t.Fatalf("control: published product's variation: %d", code)
	}
	if code, b := anon("/wp-json/wc/store/v1/products/" + itoa64(hidden)); code != http.StatusNotFound || strings.Contains(b, "Unreleased") {
		t.Errorf("draft product's variation served: %d", code)
	}
	for _, q := range []string{"?type=variation", "?type=variation&include=" + itoa64(hidden)} {
		if _, b := anon("/wp-json/wc/store/v1/products" + q); strings.Contains(b, "Unreleased") {
			t.Errorf("draft product's variation listed (%s)", q)
		}
	}
	if _, b := anon("/wp-json/wc/store/v1/products?type=variation"); !strings.Contains(b, "Live-Tee-SKU") {
		t.Error("control: published product's variation not listed")
	}
}

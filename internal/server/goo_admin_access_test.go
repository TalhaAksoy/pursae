package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Store customers and members of a Memberships plan never reach wp-admin: page views go to My Account,
// form posts are refused, and signing in lands on My Account. A shop manager keeps wp-admin.
func TestGooCustomersAndMembersNoAdmin(t *testing.T) {
	base, _, srv := gooSite(t)
	ctx := context.Background()
	myAccount := srv.gooAccountURL(ctx, "")
	if myAccount == "" || strings.Contains(myAccount, "/wp-admin") {
		t.Fatalf("My Account URL %q", myAccount)
	}

	plan := &gooMembershipPlan{Name: "Gold", AccessMethod: "manual"}
	if err := srv.gmemSavePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ login, role string }{{"cust", "customer"}, {"memb", "subscriber"}, {"subs", "subscriber"}} {
		id := asCreateUser(t, srv, tc.login, tc.role, asStrongPass)
		if tc.login == "memb" {
			if _, err := srv.gmemGrant(ctx, id, plan, 0, 0, "test"); err != nil {
				t.Fatal(err)
			}
		}
		c := asNewClient()
		code, _, loc := asLogin(t, c, base, "/wp-login", tc.login, asStrongPass)
		if code != http.StatusFound || strings.Contains(loc, "/wp-admin") {
			t.Errorf("%s login: %d → %q", tc.login, code, loc)
		}
		// Asked to go to wp-admin after signing in: still My Account.
		lc := asNewClient()
		code, _, loc = post(t, lc, base+"/wp-login", url.Values{"log": {tc.login}, "pwd": {asStrongPass}, "redirect_to": {"/wp-admin/"}})
		if code != http.StatusFound || loc != myAccount {
			t.Errorf("%s login redirect_to=/wp-admin/: %d → %q, want %q", tc.login, code, loc, myAccount)
		}
		for _, p := range []string{"/wp-admin/", "/wp-admin/profile", "/wp-admin/edit", "/wp-admin/admin?page=goocommerce"} {
			code, _, loc := get(t, c, base+p)
			if code != http.StatusFound || loc != myAccount {
				t.Errorf("%s GET %s: %d → %q, want %q", tc.login, p, code, loc, myAccount)
			}
		}
		if code, _, _ := post(t, c, base+"/wp-admin/profile", url.Values{"email": {"x@example.test"}}); code != http.StatusForbidden {
			t.Errorf("%s POST /wp-admin/profile: %d", tc.login, code)
		}
	}

	// With Pursae Forum on too, customers and plan members still go to My Account; a forum-only member
	// goes to the forum account page.
	if err := srv.forumActivate(ctx); err != nil {
		t.Fatal(err)
	}
	asCreateUser(t, srv, "fp", "forum_participant", asStrongPass)
	for login, want := range map[string]string{"cust": myAccount, "memb": myAccount, "fp": srv.forumURL(gooTestCtx(), "account")} {
		c := asNewClient()
		asLogin(t, c, base, "/wp-login", login, asStrongPass)
		if code, _, loc := get(t, c, base+"/wp-admin/"); code != http.StatusFound || loc != want {
			t.Errorf("forum on, %s GET /wp-admin/: %d → %q, want %q", login, code, loc, want)
		}
	}

	asCreateUser(t, srv, "mgr", "shop_manager", asStrongPass)
	c := asNewClient()
	asLogin(t, c, base, "/wp-login", "mgr", asStrongPass)
	if code, _, loc := get(t, c, base+"/wp-admin/"); code != http.StatusOK {
		t.Errorf("shop_manager GET /wp-admin/: %d → %q", code, loc)
	}
}

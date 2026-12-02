package server

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// gontactDuplicateLink finds the Duplicate (action=copy) link of form id on the Contact Forms list.
func gontactDuplicateLink(t *testing.T, c *http.Client, base string, id int64) string {
	t.Helper()
	_, body, _ := get(t, c, base+"/wp-admin/admin?page=wpcf7")
	re := regexp.MustCompile(`href="(/wp-admin/admin\?page=wpcf7&amp;[^"]*action=copy[^"]*)"`)
	for _, m := range re.FindAllStringSubmatch(body, -1) {
		link := html.UnescapeString(m[1])
		u, err := url.Parse(link)
		if err != nil {
			continue
		}
		if u.Query().Get("post") == strconv.FormatInt(id, 10) {
			return link
		}
	}
	t.Fatalf("no Duplicate link for form %d", id)
	return ""
}

// gontactDuplicate runs the copy action for form id as the given client and returns the new form id.
func gontactDuplicate(t *testing.T, c *http.Client, base string, id int64) int64 {
	t.Helper()
	u, err := url.Parse(gontactDuplicateLink(t, c, base, id))
	if err != nil {
		t.Fatal(err)
	}
	// A posted bulk action names the form in post_ID (the query "post" is read for GET links).
	code, _, loc := post(t, c, base+u.Path+"?page=wpcf7", url.Values{"action": {"copy"}, "post_ID": {u.Query().Get("post")},
		"_wpnonce": {u.Query().Get("_wpnonce")}})
	if code != http.StatusFound || !strings.Contains(loc, "message=created") {
		t.Fatalf("copy form %d: %d %s", id, code, loc)
	}
	m := regexp.MustCompile(`post=(\d+)`).FindStringSubmatch(loc)
	if m == nil {
		t.Fatalf("copy form %d: no new id in %s", id, loc)
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return n
}

// A form copied through the Duplicate action is a new template, so it is filtered with the
// copying user's capabilities: a user without unfiltered_html gets the source template filtered
// like a template that user saves, while an administrator's copy is stored byte for byte. The
// source form is never touched.
func TestGontactCopyTemplateFiltersWithoutUnfilteredHTML(t *testing.T) {
	base, c, srv := gontactSetup(t, true)
	ctx := context.Background()
	source := "<p>Hi</p><script>marker()</script><b data-x=\"1\">m</b>\n[text* your-name]\n[submit \"Send\"]"
	src := &gfForm{Title: "Source", AuthorID: 1, Locale: "en_US", Messages: map[string]string{}, Form: source}
	if err := srv.gontactSave(ctx, src, 1); err != nil {
		t.Fatal(err)
	}

	stored := func(id int64) (*gfForm, string) {
		t.Helper()
		f, err := srv.gontactForm(ctx, id)
		if err != nil {
			t.Fatalf("form %d: %v", id, err)
		}
		p, err := srv.store.GetPost(ctx, id)
		if err != nil {
			t.Fatalf("post %d: %v", id, err)
		}
		return f, p.Content
	}

	// A user who holds edit_posts and publish_pages but not unfiltered_html.
	uid := asCreateUser(t, srv, "copier", "editor", asStrongPass)
	if err := srv.store.SetUserCapExceptions(ctx, uid, map[string]string{"publish_pages": "allow", "unfiltered_html": "deny"}); err != nil {
		t.Fatal(err)
	}
	ed := asNewClient()
	if code, _, _ := asLogin(t, ed, base, "/wp-login", "copier", asStrongPass); code != http.StatusFound {
		t.Fatalf("login: %d", code)
	}
	if u, err := srv.store.UserByID(ctx, uid); err != nil || !u.Can("publish_pages", nil) || u.Can("unfiltered_html", nil) {
		t.Fatalf("capabilities of the copying user: %v %+v", err, u)
	}

	cpID := gontactDuplicate(t, ed, base, src.ID)
	cp, cpContent := stored(cpID)
	for _, v := range []struct{ name, value string }{{"_form", cp.Form}, {"post content", cpContent}} {
		if strings.Contains(v.value, "<script") || strings.Contains(v.value, "data-x") {
			t.Errorf("copied %s kept markup its author may not save: %q", v.name, v.value)
		}
		if !strings.Contains(v.value, "<p>Hi</p>") || !strings.Contains(v.value, "<b>m</b>") {
			t.Errorf("copied %s lost the inert markup: %q", v.name, v.value)
		}
		if !strings.Contains(v.value, "[text* your-name]") || !strings.Contains(v.value, `[submit "Send"]`) {
			t.Errorf("copied %s lost the form tags: %q", v.name, v.value)
		}
	}

	// An administrator's copy keeps the template exactly.
	adminID := gontactDuplicate(t, c, base, src.ID)
	if admin, _ := stored(adminID); admin.Form != source {
		t.Errorf("administrator's copy changed:\nwant %q\ngot  %q", source, admin.Form)
	}

	// Copying never changes the source form.
	if f, content := stored(src.ID); f.Form != source || content != source {
		t.Errorf("source form changed: _form %q content %q", f.Form, content)
	}
}

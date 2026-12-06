package server

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"wpgo/internal/store"
)

// A forged comment_author_email cookie must not reveal another person's pending comment;
// the real author still sees theirs through the signed pending-comments cookie.
func TestPendingCommentPreviewNeedsSignedCookie(t *testing.T) {
	ts, c, srv := testServerBuilderOff(t)
	base := ts.URL
	ctx := context.Background()
	installFrontSite(t, base, c, srv)
	if err := srv.settings.Set(ctx, map[string]any{"comment_moderation": true}); err != nil {
		t.Fatal(err)
	}
	lb := srv.links(ctx)
	hello, _ := srv.store.PostBySlug(ctx, "post", "hello-world")
	helloURL := base + pathOf(t, base, lb.Permalink(hello))

	victim := &store.Comment{PostID: hello.ID, AuthorName: "Victim", AuthorEmail: "victim@example.test", Content: "Victim secret pending text", Status: "pending", AuthorIP: "10.9.9.9"}
	if err := srv.store.InsertComment(ctx, victim); err != nil {
		t.Fatal(err)
	}
	srv.purgeTags("post:" + itoa64(hello.ID))

	req, _ := http.NewRequest("GET", helloURL, nil)
	req.AddCookie(&http.Cookie{Name: "comment_author_email", Value: url.QueryEscape("victim@example.test")})
	req.AddCookie(&http.Cookie{Name: pendingCommentsCookie, Value: itoa64(victim.ID) + ".deadbeef"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "Victim secret pending text") {
		t.Fatal("forged comment_author_email cookie revealed another person's pending comment")
	}

	jar, _ := cookiejar.New(nil)
	author := &http.Client{Jar: jar, CheckRedirect: c.CheckRedirect}
	code, _, loc := post(t, author, base+"/wp-comments-post", url.Values{"comment_post_ID": {itoa64(hello.ID)}, "comment": {"My own held comment"}, "author": {"Me"}, "email": {"me@example.test"}})
	if code != http.StatusFound {
		t.Fatalf("submit: %d %s", code, loc)
	}
	_, page, _ := get(t, author, helloURL)
	if !strings.Contains(page, "My own held comment") {
		t.Error("author no longer sees their own pending comment")
	}
	if strings.Contains(page, "Victim secret pending text") {
		t.Error("author sees someone else's pending comment")
	}
}

// On an https site every visitor cookie carries Secure, also when the request reaches the server as plain
// http from a TLS proxy that is not trusted (cookieSecure, as setLoginCookie): the pending-comment cookie,
// the language cookie and the wishlist cookie used to look only at the request's own TLS.
func TestVisitorCookiesSecureOnHTTPSSite(t *testing.T) {
	_, _, srv := testServerBuilderOff(t)
	ctx := context.Background()
	plain := httptest.NewRequest("GET", "http://example.test/", nil)
	if err := srv.settings.Set(ctx, map[string]any{"home": "http://example.test"}); err != nil {
		t.Fatal(err)
	}
	if srv.cookieSecure(plain) {
		t.Error("http site: cookieSecure = true on a plain request")
	}
	if err := srv.settings.Set(ctx, map[string]any{"home": "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	if !srv.cookieSecure(plain) {
		t.Error("https site: cookieSecure = false on a plain request from an untrusted proxy")
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = plain
	srv.rememberPendingComment(c, 42, 3600)
	got := w.Header().Get("Set-Cookie")
	if !strings.Contains(got, pendingCommentsCookie+"=") || !strings.Contains(got, "Secure") {
		t.Errorf("pending comment cookie on an https site: %q", got)
	}
}

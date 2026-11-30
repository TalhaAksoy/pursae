package server

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"wpgo/internal/store"
)

// queryBlocksFetch GETs a page as a visitor with the given cookies.
func queryBlocksFetch(t *testing.T, u string, cookies ...*http.Cookie) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// The Query Loop block lists nothing of a post type that is not viewable on the front (an
// unregistered or public=false Custom Fields type), while posts still list.
func TestQueryLoopNonViewableType(t *testing.T) {
	ts, c, srv := testServerBuilderOff(t)
	installAndLogin(t, ts, c)
	if err := srv.settings.Set(context.Background(), map[string]any{"wpgo_cache_enabled": false}); err != nil {
		t.Fatal(err)
	}
	srv.configureCache()
	ctx := context.Background()
	// A Pursae Custom Fields type registered with public=false.
	if _, err := srv.store.Pool.Exec(ctx, `INSERT INTO content_types (slug, name, hierarchical, public, rest_base, is_builtin, supports, labels)
		VALUES ('secret_cpt', 'Secrets', false, false, 'secret_cpt', false, '{"title":true,"editor":true}', '{"name":"Secrets"}') ON CONFLICT (slug) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	acfgoRegistry.Lock()
	acfgoRegistry.types["secret_cpt"] = &acfgoPostTypeDef{Name: "secret_cpt", Public: false, ShowUI: true, Labels: map[string]string{"name": "Secrets"}}
	acfgoRegistry.Unlock()
	t.Cleanup(func() {
		acfgoRegistry.Lock()
		delete(acfgoRegistry.types, "secret_cpt")
		acfgoRegistry.Unlock()
	})
	now := time.Now()
	hidden := &store.Post{Type: "secret_cpt", Status: "publish", Title: "HIDDEN-CPT-TITLE", Slug: "hidden-cpt", Content: "<p>HIDDEN-CPT-BODY</p>", AuthorID: 1, PublishedAt: &now}
	shown := &store.Post{Type: "post", Status: "publish", Title: "SHOWN-POST-TITLE", Slug: "shown-post", Content: "<p>x</p>", AuthorID: 1, PublishedAt: &now}
	for _, p := range []*store.Post{hidden, shown} {
		if err := srv.store.InsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	loop := func(pt string) string {
		return `<!-- wp:query {"queryId":1,"query":{"postType":"` + pt + `","perPage":5,"inherit":false}} --><div class="wp-block-query"><!-- wp:post-template --><!-- wp:post-title /--><!-- wp:post-content /--><!-- /wp:post-template --><!-- wp:query-no-results --><p>NO-RESULTS-FALLBACK</p><!-- /wp:query-no-results --></div><!-- /wp:query -->`
	}
	page := &store.Post{Type: "page", Status: "publish", Title: "Loops", Slug: "loops", Content: loop("secret_cpt") + loop("post"), AuthorID: 1, PublishedAt: &now}
	if err := srv.store.InsertPost(ctx, page); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.links(ctx).Permalink(page))
	body := queryBlocksFetch(t, ts.URL+u.RequestURI())
	if !strings.Contains(body, "SHOWN-POST-TITLE") {
		t.Fatal("control: the post loop is empty")
	}
	if strings.Contains(body, "HIDDEN-CPT") {
		t.Error("Query Loop renders entries of a non-viewable post type")
	}
}

// The Comments block shows a pending comment only to its proven author, never to a visitor who
// merely sets the commenter's e-mail in the comment_author_email cookie.
func TestCommentsBlockPendingNeedsSignedCookie(t *testing.T) {
	ts, c, srv := testServerBuilderOff(t)
	installAndLogin(t, ts, c)
	ctx := context.Background()
	if err := srv.settings.Set(ctx, map[string]any{"wpgo_cache_enabled": false}); err != nil {
		t.Fatal(err)
	}
	srv.configureCache()
	now := time.Now()
	content := `<!-- wp:comments --><div class="wp-block-comments"><!-- wp:comment-template --><!-- wp:comment-author-name /--><!-- wp:comment-content /--><!-- /wp:comment-template --></div><!-- /wp:comments -->`
	p := &store.Post{Type: "post", Status: "publish", Title: "Comment Blocks", Slug: "comment-blocks", Content: content, AuthorID: 1, CommentStatus: "open", PublishedAt: &now}
	if err := srv.store.InsertPost(ctx, p); err != nil {
		t.Fatal(err)
	}
	ok := &store.Comment{PostID: p.ID, AuthorName: "Ada", AuthorEmail: "ada@example.test", Content: "APPROVED-COMMENT-TEXT", Status: "approved"}
	held := &store.Comment{PostID: p.ID, AuthorName: "Victim", AuthorEmail: "victim@example.test", Content: "HELD-COMMENT-TEXT", Status: "pending"}
	for _, cm := range []*store.Comment{ok, held} {
		if err := srv.store.InsertComment(ctx, cm); err != nil {
			t.Fatal(err)
		}
	}
	u, _ := url.Parse(srv.links(ctx).Permalink(p))
	target := ts.URL + u.RequestURI()
	body := queryBlocksFetch(t, target, &http.Cookie{Name: "comment_author_email", Value: url.QueryEscape("victim@example.test")})
	if !strings.Contains(body, "APPROVED-COMMENT-TEXT") {
		t.Fatal("control: the approved comment is not shown")
	}
	if strings.Contains(body, "HELD-COMMENT-TEXT") {
		t.Error("Comments block shows a pending comment to a forged comment_author_email cookie")
	}
	signed := &http.Cookie{Name: pendingCommentsCookie, Value: itoa64(held.ID) + "." + srv.pendingCommentMAC(held.ID)}
	if body := queryBlocksFetch(t, target, signed, &http.Cookie{Name: "comment_author_email", Value: url.QueryEscape("victim@example.test")}); !strings.Contains(body, "HELD-COMMENT-TEXT") {
		t.Error("control: the author (signed cookie) no longer sees their pending comment")
	}
}

package server

import (
	"context"
	"testing"
	"time"

	"wpgo/internal/store"
)

// Pursae SEO's "previously used keyphrase" check and the Bulk Editor name only posts the viewer
// may read or edit: other users' private and draft posts stay out for a contributor or author.
func TestSEOGoAnalysisAndBulkScopedToViewer(t *testing.T) {
	ts, c, srv := testServerBuilderOff(t)
	installAndLogin(t, ts, c)
	ctx := context.Background()
	if err := srv.settings.Set(ctx, map[string]any{"native_seogo": true}); err != nil {
		t.Fatal(err)
	}
	authorID := asCreateUser(t, srv, "seoauthor", "author", asStrongPass)
	now := time.Now()
	mk := func(title, status string, owner int64) *store.Post {
		p := &store.Post{Type: "post", Status: status, Title: title, Slug: title, Content: "<p>words</p>", AuthorID: owner, PublishedAt: &now,
			Meta: map[string]any{"_seogo_focus": "zebra strategy"}}
		if err := srv.store.InsertPost(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mk("admin-private-secret-title", "private", 1)
	mk("admin-draft-secret-title", "draft", 1)
	own := mk("author-own-draft", "draft", authorID)
	author, err := srv.store.UserByID(ctx, authorID)
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := srv.store.UserByID(ctx, 1)

	probe := &store.Post{Type: "post", Status: "draft", Title: "probe", Meta: map[string]any{"_seogo_focus": "zebra strategy"}}
	sc := &seogoCtx{s: srv, ctx: ctx, lb: srv.links(ctx), Kind: "single", Post: probe}
	has := func(list []string, want string) bool {
		for _, v := range list {
			if v == want {
				return true
			}
		}
		return false
	}
	if in := srv.seogoAnalysisInputFor(ctx, sc, admin); !has(in.UsedBy, "admin-private-secret-title") {
		t.Fatalf("control: the administrator's analysis lacks the private post: %v", in.UsedBy)
	}
	in := srv.seogoAnalysisInputFor(ctx, sc, author)
	if has(in.UsedBy, "admin-private-secret-title") || has(in.UsedBy, "admin-draft-secret-title") {
		t.Errorf("analysis names another user's non-public posts to an author: %v", in.UsedBy)
	}
	if !has(in.UsedBy, "author-own-draft") {
		t.Errorf("control: the author's own draft is not named: %v", in.UsedBy)
	}

	rows, _ := srv.seogoBulkRows(ctx, author, "post", "", 50, 1)
	seen := map[int64]bool{}
	for _, r := range rows {
		seen[r.ID] = true
		if r.Title == "admin-private-secret-title" || r.Title == "admin-draft-secret-title" {
			t.Errorf("Bulk Editor lists another user's %s post to an author", r.Status)
		}
	}
	if !seen[own.ID] {
		t.Error("control: the Bulk Editor does not list the author's own post")
	}
	if rows, _ := srv.seogoBulkRows(ctx, admin, "post", "", 50, 1); len(rows) < 3 {
		t.Errorf("control: the administrator's Bulk Editor lists %d posts", len(rows))
	}
}

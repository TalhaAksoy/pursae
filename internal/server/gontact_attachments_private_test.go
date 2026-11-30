package server

import (
	"context"
	"testing"

	"wpgo/internal/store"
)

// A contact form's File attachments may not name a private uploads file (a Commerce download)
// the saving user cannot read through the media layer: an editor's save is refused, an
// administrator's and a public uploads path are accepted.
func TestGontactAttachmentsPrivateUploadsRefused(t *testing.T) {
	_, _, srv := gontactSetup(t, true)
	ctx := context.Background()
	a := &store.Attachment{UploaderID: 1, Slug: "paid", FilePath: "private/2026/11/paid.pdf", Mime: "application/pdf", Title: "Paid",
		Meta: map[string]any{mediaCommerceDownloadMeta: true}}
	if err := srv.store.InsertAttachment(ctx, a); err != nil {
		t.Fatal(err)
	}
	editor := asCreateUser(t, srv, "eddie", "editor", asStrongPass)
	form := func(att string) *gfForm {
		f := srv.gontactDefaultForm()
		f.Title = "Contact"
		f.Mail.Attachments = att
		return f
	}
	if err := srv.gontactSave(ctx, form("uploads/2026/11/brochure.pdf"), editor); err != nil {
		t.Fatalf("control: a public uploads attachment: %v", err)
	}
	for _, p := range []string{"uploads/private/2026/11/paid.pdf", "/uploads/./private/2026/11/paid.pdf", "uploads/2026/../private/2026/11/paid.pdf"} {
		if err := srv.gontactSave(ctx, form(p), editor); err == nil {
			t.Errorf("an editor saved a private Commerce download as a form attachment: %s", p)
		}
	}
	if err := srv.gontactSave(ctx, form("uploads/private/2026/11/paid.pdf"), 1); err != nil {
		t.Errorf("control: the administrator's save: %v", err)
	}
}

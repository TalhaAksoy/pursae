package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"wpgo/internal/gocdn"
)

// gocdnVariantKeys lists the bucket's image-variant objects of one source file.
func gocdnVariantKeys(s *gocdnTestSite, rel string) []string {
	var out []string
	for _, k := range s.fake.Keys("media") {
		if strings.HasPrefix(k, gocdnVariantBucketPrefix(rel)) {
			out = append(out, k)
		}
	}
	return out
}

func gocdnWaitVariants(t *testing.T, s *gocdnTestSite, rel string, present bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for (len(gocdnVariantKeys(s, rel)) > 0) != present {
		if time.Now().After(deadline) {
			t.Fatalf("bucket variants of %s: present=%v, want %v (%v)", rel, !present, present, s.fake.Keys("media"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The image cache bucket keeps variants under their source, and deleting the attachment or
// making it private drops them from the bucket too (they are public-read and immutable).
func TestGoCDNBucketVariantsDroppedWithSource(t *testing.T) {
	s := gocdnSite(t)
	s.configure(nil)
	if code, _, _ := s.pageForm("images", url.Values{"img-enabled": {"1"}, "img-sign": {"1"}, "img-max-width": {"1000"}, "img-max-height": {"1000"},
		"img-quality": {"70"}, "img-webp": {"1"}, "img-cache-bucket": {"1"}, "img-rewrite-quality": {"80"}, "img-max-source-mp": {"60"}}); code != http.StatusFound {
		t.Fatal("save image settings")
	}
	ctx := context.Background()
	anon := gocdnAnon()
	variant := func(att map[string]any) string {
		src := att["source_url"].(string)
		rel := src[strings.Index(src, "/wp-content/uploads/")+len("/wp-content/uploads/"):]
		u := s.srv.gocdnImageURL(ctx, rel, gocdn.ImageParams{W: 120})
		resp := doGet(t, anon, s.ts.URL+u[strings.Index(u, "/cdn-img/"):], map[string]string{"Accept": "image/webp"})
		readAll(resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("variant: %d", resp.StatusCode)
		}
		gocdnWaitVariants(t, s, rel, true)
		return rel
	}
	del := s.upload("to-delete.jpg", gocdnTestImage(400, 300, "jpeg"))
	delRel := variant(del)
	if code, _, raw := s.restJSON(http.MethodDelete, "/wp-json/wp/v2/media/"+itoa64(int64(del["id"].(float64)))+"?force=true", nil); code != http.StatusOK {
		t.Fatalf("delete: %d %s", code, raw)
	}
	gocdnWaitVariants(t, s, delRel, false)

	priv := s.upload("to-private.jpg", gocdnTestImage(400, 300, "jpeg"))
	privRel := variant(priv)
	a, err := s.srv.store.GetAttachment(ctx, int64(priv["id"].(float64)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.srv.mediaSetPrivate(ctx, a, true); err != nil {
		t.Fatal(err)
	}
	gocdnWaitVariants(t, s, privRel, false)
}

// A deleted attachment whose bucket object delete is pending (its row detached, media_id NULL) is
// never delivered: not through the image service, not through a fetch-back or a private link.
func TestGoCDNDetachedItemNotDelivered(t *testing.T) {
	s := gocdnSite(t)
	s.configure(url.Values{"public-read": nil})
	if code, _, _ := s.pageForm("images", url.Values{"img-enabled": {"1"}, "img-sign": {"1"}, "img-max-width": {"1000"}, "img-max-height": {"1000"},
		"img-quality": {"70"}, "img-max-source-mp": {"60"}}); code != http.StatusFound {
		t.Fatal("save image settings")
	}
	ctx := context.Background()
	att := s.upload("pending.jpg", gocdnTestImage(400, 300, "jpeg"))
	src := att["source_url"].(string)
	rel := src[strings.Index(src, "/wp-content/uploads/")+len("/wp-content/uploads/"):]
	a, _ := s.srv.store.GetAttachment(ctx, int64(att["id"].(float64)))
	if _, err := s.srv.gocdnOffloadAttachment(ctx, s.srv.gocdnLoad(), mustClient(t, s.srv), a); err != nil {
		t.Fatal(err)
	}
	s.srv.gocdnRemoveLocal(ctx, a.ID)
	fetch := func(w int) int {
		u := s.srv.gocdnImageURL(ctx, rel, gocdn.ImageParams{W: w})
		resp := doGet(t, gocdnAnon(), s.ts.URL+u[strings.Index(u, "/cdn-img/"):], nil)
		readAll(resp)
		return resp.StatusCode
	}
	if code := fetch(150); code != http.StatusOK {
		t.Fatalf("control: the live attachment through the image service: %d", code)
	}
	if _, err := s.srv.store.Pool.Exec(ctx, `UPDATE gocdn_items SET media_id = NULL WHERE path = $1`, rel); err != nil {
		t.Fatal(err)
	}
	if code := fetch(160); code == http.StatusOK {
		t.Error("a detached (pending delete) item is served by the image service")
	}
	if err := s.srv.gocdnEnsureLocal(ctx, rel); err == nil {
		t.Error("a detached (pending delete) item is fetched back to the server")
	}
	if s.srv.gocdnLiveItemByPath(ctx, rel) != nil || s.srv.gocdnItemByPath(ctx, rel) == nil {
		t.Error("gocdnLiveItemByPath: a detached row counts as live, or the housekeeping lookup lost it")
	}
}

package server

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
)

// anonHTTPClient is a client with no session cookie and no redirects followed.
func anonHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// anonFormPost sends an anonymous multipart POST (one "file" part of size bytes) and returns the status.
func anonFormPost(t *testing.T, client *http.Client, baseURL, method, target string, size int) int {
	t.Helper()
	body, ct := t2nMultipart(t, size, map[string]string{"field": "x"})
	req, err := http.NewRequest(method, baseURL+target, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", ct)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// The add-on upload URL carries the store's own body bound for an anonymous request, whatever the
// store's state: a body over the bound is answered 413 before any handler reads it.
func TestAnonAddonUploadBodyLimitGontactForm(t *testing.T) {
	ts, c, srv := testServerBuilderOff(t)
	installAndLogin(t, ts, c)
	if err := srv.settings.Set(context.Background(), map[string]any{gontactSetting: true}); err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	anon := anonHTTPClient()

	if code := anonFormPost(t, anon, ts.URL, http.MethodPost, "/?goo-ajax=addon_upload", 40<<20); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 40 MiB anonymous upload: %d, want 413", code)
	}
	if files, _ := filepath.Glob(filepath.Join(tmp, "multipart-*")); len(files) != 0 {
		t.Errorf("an over-limit upload spooled to disk: %v", files)
	}
	// A body below the bound is still served by the site, not refused by the limit.
	if code := anonFormPost(t, anon, ts.URL, http.MethodPost, "/?goo-ajax=addon_upload", 2<<20); code == http.StatusRequestEntityTooLarge {
		t.Error("a 2 MiB anonymous upload was refused by the body limit")
	}
	// The upload bound belongs to the upload POST: another path keeps the visitor limit.
	if code := anonFormPost(t, anon, ts.URL, http.MethodPost, "/wp-login", 40<<20); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 40 MiB anonymous POST to /wp-login: %d, want 413", code)
	}
	// A GET is not the upload form post, so the visitor limit stays.
	if code := anonFormPost(t, anon, ts.URL, http.MethodGet, "/?goo-ajax=addon_upload", 40<<20); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 40 MiB GET with the upload query: %d, want 413", code)
	}
}

// With the store on, the upload URL keeps the store's own bound: over it the request is answered
// 413 before the nonce is read, below it the route answers as it did before.
func TestAnonAddonUploadBodyLimitStore(t *testing.T) {
	base, _, srv := gooSite(t)
	ctx := context.Background()
	if err := srv.gooSetExtension(ctx, paoKey, true); err != nil {
		t.Fatal(err)
	}
	anon := anonHTTPClient()

	// The default setting (5 MB plus framing, 8 MB at least): a 2 MiB upload is answered by the route.
	if code := anonFormPost(t, anon, base, http.MethodPost, "/?goo-ajax=addon_upload", 2<<20); code != http.StatusForbidden {
		t.Errorf("a 2 MiB anonymous upload without a nonce: %d, want 403", code)
	}
	// max_upload_mb = 1 keeps the 8 MB floor, so a 10 MiB upload is over the bound.
	if err := srv.gooSetOpts(ctx, map[string]any{"ext_" + paoKey + "_settings": map[string]any{"max_upload_mb": float64(1)}}); err != nil {
		t.Fatal(err)
	}
	if code := anonFormPost(t, anon, base, http.MethodPost, "/?goo-ajax=addon_upload", 10<<20); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 10 MiB anonymous upload with max_upload_mb=1: %d, want 413", code)
	}
	if code := anonFormPost(t, anon, base, http.MethodPost, "/?goo-ajax=addon_upload", 2<<20); code != http.StatusForbidden {
		t.Errorf("a 2 MiB anonymous upload with max_upload_mb=1: %d, want 403", code)
	}
	// A store that accepts files larger than the visitor limit keeps doing so: with max_upload_mb = 50
	// a 40 MiB upload reaches the route (403 without a nonce), as it did while the URL was exempt.
	if err := srv.gooSetOpts(ctx, map[string]any{"ext_" + paoKey + "_settings": map[string]any{"max_upload_mb": float64(50)}}); err != nil {
		t.Fatal(err)
	}
	if code := anonFormPost(t, anon, base, http.MethodPost, "/?goo-ajax=addon_upload", 40<<20); code != http.StatusForbidden {
		t.Errorf("a 40 MiB anonymous upload with max_upload_mb=50: %d, want 403 (answered by the route)", code)
	}
}

package server

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"sync/atomic"
	"testing"
)

// anonHTTPClient is a client with no session cookie and no redirects followed.
func anonHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// countingBody counts the body bytes the client hands to the connection: how much of the body the
// server was still willing to take before the request ended.
type countingBody struct {
	r io.Reader
	n atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.n.Add(int64(n))
	return n, err
}

func (b *countingBody) Close() error { return nil }

func (b *countingBody) sent() int64 { return b.n.Load() }

// repeatByte is size copies of one byte, generated as the body is sent instead of held in memory.
type repeatByte struct {
	b byte
	n int64
}

func (r *repeatByte) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.n {
		p = p[:r.n]
	}
	for i := range p {
		p[i] = r.b
	}
	r.n -= int64(len(p))
	return len(p), nil
}

// multipartStream is the multipart body t2nMultipart builds (one "file" part of size bytes), generated
// while it is sent so a test can send a body far larger than it wants to allocate.
func multipartStream(t *testing.T, size int) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("field", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.CreateFormFile("file", "big.bin"); err != nil {
		t.Fatal(err)
	}
	head := buf.Len() // fields and the file part's header; the file content follows
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return io.MultiReader(
		bytes.NewReader(buf.Bytes()[:head]),
		&repeatByte{b: 'x', n: int64(size)},
		bytes.NewReader(buf.Bytes()[head:]),
	), w.FormDataContentType()
}

// anonUpload sends an anonymous multipart POST (one "file" part of size bytes) and reports the status
// and how many body bytes the client handed to the connection. With declared set the length is
// announced, otherwise the body is sent chunked.
func anonUpload(t *testing.T, client *http.Client, method, baseURL, target string, size int, declared bool) (int, int64) {
	t.Helper()
	var body io.Reader
	var ct string
	if declared {
		buf, ctype := t2nMultipart(t, size, map[string]string{"field": "x"})
		body, ct = buf, ctype
	} else {
		body, ct = multipartStream(t, size)
	}
	req, err := http.NewRequest(method, baseURL+target, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", ct)
	counter := &countingBody{r: req.Body}
	req.Body, req.GetBody = counter, nil
	if !declared {
		req.ContentLength = -1 // unknown: the body goes out chunked
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	resp.Body.Close()
	return resp.StatusCode, counter.sent()
}

// anonFormPost sends an anonymous multipart POST (one "file" part of size bytes) and returns the status.
func anonFormPost(t *testing.T, client *http.Client, baseURL, method, target string, size int) int {
	t.Helper()
	code, _ := anonUpload(t, client, method, baseURL, target, size, true)
	return code
}

// The add-on upload URL carries the store's own body bound for an anonymous request, whatever the
// store's state: a body over the bound is answered 413 before any handler reads it, so the client
// hands only a small part of it to the connection.
func TestAnonAddonUploadBodyLimitGontactForm(t *testing.T) {
	ts, c, srv := testServerBuilderOff(t)
	installAndLogin(t, ts, c)
	if err := srv.settings.Set(context.Background(), map[string]any{gontactSetting: true}); err != nil {
		t.Fatal(err)
	}
	anon := anonHTTPClient()

	// The contact form fallback parses the posted form, so without the limit this request would read
	// the whole 40 MiB body.
	code, sent := anonUpload(t, anon, http.MethodPost, ts.URL, "/?goo-ajax=addon_upload", 40<<20, true)
	if code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 40 MiB anonymous upload: %d, want 413", code)
	}
	if sent > 4<<20 {
		t.Errorf("the server took %d body bytes of a 40 MiB upload, want well under 4 MiB", sent)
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
	// max_upload_mb = 1 keeps the 8 MB floor, so a 10 MiB upload is over the bound and is answered
	// before the route parses it into a form.
	if err := srv.gooSetOpts(ctx, map[string]any{"ext_" + paoKey + "_settings": map[string]any{"max_upload_mb": float64(1)}}); err != nil {
		t.Fatal(err)
	}
	code, sent := anonUpload(t, anon, http.MethodPost, base, "/?goo-ajax=addon_upload", 10<<20, true)
	if code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 10 MiB anonymous upload with max_upload_mb=1: %d, want 413", code)
	}
	if sent > 4<<20 {
		t.Errorf("the server took %d body bytes of a 10 MiB upload, want well under 4 MiB", sent)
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

// The request shape matters: only a POST to the site root carries the store's upload bound. A GET, or
// a POST to another path, keeps the 32 MiB visitor limit, so a 10 MiB body (over the 8 MiB store
// bound, under the visitor limit) is not refused there.
func TestAnonAddonUploadRequestBodyShape(t *testing.T) {
	base, _, srv := gooSite(t)
	if err := srv.gooSetExtension(context.Background(), paoKey, true); err != nil {
		t.Fatal(err)
	}
	anon := anonHTTPClient()
	const size = 10 << 20

	if code := anonFormPost(t, anon, base, http.MethodGet, "/?goo-ajax=addon_upload", size); code == http.StatusRequestEntityTooLarge {
		t.Errorf("a 10 MiB GET with the upload query: %d, want no 413 (visitor limit)", code)
	}
	if code := anonFormPost(t, anon, base, http.MethodPost, "/sample-page/?goo-ajax=addon_upload", size); code == http.StatusRequestEntityTooLarge {
		t.Errorf("a 10 MiB POST to another path: %d, want no 413 (visitor limit)", code)
	}
	if code := anonFormPost(t, anon, base, http.MethodPost, "/?goo-ajax=addon_upload", size); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 10 MiB upload POST: %d, want 413", code)
	}
}

// With the product add-on extension off there is no upload route, so a stored max_upload_mb above the
// visitor limit must not raise an anonymous request's limit: a 40 MiB upload keeps the 32 MiB limit.
func TestAnonAddonUploadBodyLimitExtensionOff(t *testing.T) {
	base, _, srv := gooSite(t)
	if err := srv.gooSetOpts(context.Background(), map[string]any{"ext_" + paoKey + "_settings": map[string]any{"max_upload_mb": float64(50)}}); err != nil {
		t.Fatal(err)
	}
	if srv.gooExtOn(paoKey) {
		t.Fatal("the product add-on extension is on")
	}
	anon := anonHTTPClient()
	code, sent := anonUpload(t, anon, http.MethodPost, base, "/?goo-ajax=addon_upload", 40<<20, true)
	if code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 40 MiB anonymous upload with the extension off: %d, want 413", code)
	}
	if sent > 4<<20 {
		t.Errorf("the server took %d body bytes of a 40 MiB upload, want well under 4 MiB", sent)
	}
	// The visitor cap bounds that stored size: with the cap lowered, a 10 MiB upload is refused too,
	// instead of the stored 50 MB applying.
	old := anonMaxBody
	anonMaxBody = 4 << 20
	t.Cleanup(func() { anonMaxBody = old })
	if code, _ := anonUpload(t, anon, http.MethodPost, base, "/?goo-ajax=addon_upload", 10<<20, true); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a 10 MiB anonymous upload with the extension off and a 4 MiB visitor cap: %d, want 413", code)
	}
}

// A request that declares no length is cut at the limit while it is read: the server never takes the
// whole body, so the client hands only the bound (plus what the connection buffers) to it.
func TestAnonAddonUploadBodyLimitChunked(t *testing.T) {
	// The client keeps writing until the server stops reading; the socket buffers hold a few MiB more
	// than the bound. The body is far larger than that.
	const body, sentMax = 96 << 20, 24 << 20

	t.Run("contact form", func(t *testing.T) {
		ts, c, srv := testServerBuilderOff(t)
		installAndLogin(t, ts, c)
		if err := srv.settings.Set(context.Background(), map[string]any{gontactSetting: true}); err != nil {
			t.Fatal(err)
		}
		code, sent := anonUpload(t, anonHTTPClient(), http.MethodPost, ts.URL, "/?goo-ajax=addon_upload", body, false)
		t.Logf("chunked 96 MiB upload with the extension off: %d after %d body bytes", code, sent)
		if sent > sentMax {
			t.Errorf("the server took %d body bytes, want at most %d of %d", sent, int64(sentMax), int64(body))
		}
	})

	t.Run("store", func(t *testing.T) {
		base, _, srv := gooSite(t)
		if err := srv.gooSetExtension(context.Background(), paoKey, true); err != nil {
			t.Fatal(err)
		}
		// The default max_upload_mb (5) bounds the upload POST at 8 MiB.
		code, sent := anonUpload(t, anonHTTPClient(), http.MethodPost, base, "/?goo-ajax=addon_upload", body, false)
		t.Logf("chunked 96 MiB upload with the store bound: %d after %d body bytes", code, sent)
		if sent > sentMax {
			t.Errorf("the server took %d body bytes, want at most %d of %d", sent, int64(sentMax), int64(body))
		}
	})
}

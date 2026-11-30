package webbuilder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The server render bundle must draw every renderStatic fixture exactly as the editor's renderStatic
// did under Node (testdata/render, exported by make builder from the same sources).
func TestServerRenderMatchesFixtures(t *testing.T) {
	bundle, err := os.ReadFile(filepath.Join("..", "..", "web", EmbedDir, RenderFile))
	if err != nil {
		t.Skip("no server render bundle (run make builder)")
	}
	r, err := NewServerRenderer(bundle, 1)
	if err != nil {
		t.Fatal(err)
	}
	opts := ServerRenderOptions{PostID: 42, SiteURL: "https://example.com", FormActionPrefix: "https://example.com/wp-json/web-builder/v2/forms/42/"}
	for _, fx := range loadRenderFixtures(t) {
		if strings.Contains(fx.name, ".sample") {
			continue
		}
		got, err := r.Render(fx.doc, opts)
		if err != nil {
			t.Fatalf("%s: %v", fx.name, err)
		}
		if got.HTML != fx.rr.HTML {
			t.Errorf("%s: html differs (got %d bytes, want %d)", fx.name, len(got.HTML), len(fx.rr.HTML))
		}
		if got.CSS != fx.rr.CSS || got.Renderer != fx.rr.Renderer || strings.Join(got.Classes, " ") != strings.Join(fx.rr.Classes, " ") {
			t.Errorf("%s: css/classes/renderer differ", fx.name)
		}
	}
}

func TestServerCatalogAndCreate(t *testing.T) {
	bundle, err := os.ReadFile(filepath.Join("..", "..", "web", EmbedDir, RenderFile))
	if err != nil {
		t.Skip("no server render bundle (run make builder)")
	}
	r, err := NewServerRenderer(bundle, 1)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := r.Catalog()
	if err != nil || !strings.Contains(string(cat), `"kind":"hero"`) {
		t.Fatalf("catalog: %v %.200s", err, cat)
	}
	sec, err := r.CreateSection([]byte(`{"kind":"features","content":{"title":"Why us"},"items":[{"title":"Fast","text":"Go","icon":"zap"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	doc := []byte(`{"site":{"brand":"#0a7","fontPair":"modern","corners":"soft"},"sections":[` + string(sec) + `]}`)
	res, err := ParseDoc(doc, DocOptions{})
	if err != nil || !res.Valid() {
		t.Fatalf("created section does not validate: %v %+v", err, res)
	}
	if _, err := r.CreateSection([]byte(`{"kind":"hero","design":"nope"}`)); err == nil || !strings.Contains(err.Error(), "unknown design") {
		t.Fatalf("bad design: %v", err)
	}
	rr, err := r.Render(res.JSON, ServerRenderOptions{PostID: 1, SiteURL: "https://x.test", FormActionPrefix: "https://x.test/f/"})
	if err != nil || !strings.Contains(rr.HTML, "Why us") {
		t.Fatalf("render: %v", err)
	}
}

// A pooled runtime is taken and held within the caller's lifetime: a canceled caller stops waiting
// and interrupts its render, and the queue is bounded.
func TestServerRendererHonoursCancellation(t *testing.T) {
	r, err := NewServerRenderer([]byte(`function __wbRender(d, o) { while (true) {} }`), 1)
	if err != nil {
		t.Fatal(err)
	}
	r.timeout = time.Minute
	// A running render stops when its caller goes away, and the runtime is free again.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := r.RenderContext(ctx, []byte(`{}`), ServerRenderOptions{}); done <- err }()
	time.Sleep(100 * time.Millisecond)
	// Meanwhile another caller whose request ends gives up waiting.
	wctx, wcancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer wcancel()
	start := time.Now()
	if _, err := r.RenderContext(wctx, []byte(`{}`), ServerRenderOptions{}); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("a waiting caller was not released: %v after %v", err, time.Since(start))
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a canceled render succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a canceled render kept running")
	}
	// The queue is bounded.
	hold, release := context.WithCancel(context.Background())
	defer release()
	go func() { _, _ = r.RenderContext(hold, []byte(`{}`), ServerRenderOptions{}) }()
	time.Sleep(100 * time.Millisecond)
	for i := 0; i < ssrMaxWaiting; i++ {
		go func() { _, _ = r.RenderContext(hold, []byte(`{}`), ServerRenderOptions{}) }()
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := r.RenderContext(context.Background(), []byte(`{}`), ServerRenderOptions{}); !errors.Is(err, ErrServerRenderBusy) {
		t.Fatalf("queue past its bound: %v", err)
	}
}

package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// hgPreviewWSDial opens a WebSocket with the given upgrade request headers, initialises it and
// waits for the ack.
func hgPreviewWSDial(t *testing.T, base string, hdr http.Header) *hgWS {
	t.Helper()
	c, err := hgDialWS(t, base, base, hdr)
	if err != nil {
		t.Fatal(err)
	}
	c.send(map[string]any{"type": "connection_init", "payload": map[string]any{}})
	if m := c.recv(); m["type"] != "connection_ack" {
		c.ws.Close()
		t.Fatalf("ack: %v", m)
	}
	return c
}

// hgPreviewWSQuery builds a subscribe message reading the draft of one article.
func hgPreviewWSQuery(id, doc string) map[string]any {
	return map[string]any{"id": id, "type": "subscribe", "payload": map[string]any{
		"query": `{ article(documentId: "` + doc + `", status: DRAFT) { title } }`}}
}

// hgPreviewRotateSecret replaces the preview secret, which invalidates every issued preview token.
func hgPreviewRotateSecret(t *testing.T, srv *Server) {
	t.Helper()
	st := srv.hgLoad()
	st.PreviewSecret = "rotated"
	if err := srv.hgSaveSettings(context.Background(), st); err != nil {
		t.Fatal(err)
	}
}

// A preview connection reads one document's draft, but the preview identity is resolved again
// before each operation: after the preview secret changed the token no longer works, as it no
// longer does on REST, so the socket closes with 4403 and the operation runs neither as preview nor
// as the public role.
func TestHeadlessGoGraphQLWebSocketPreviewRecheck(t *testing.T) {
	base, _, srv := hgSite(t)
	hgModel(t, srv)
	full := hgNewToken(t, srv, &hgToken{Name: "Full", Kind: "full-access"})
	doc := hgDocOf(t, hgCall(t, base, "POST", "/articles", full, map[string]any{"data": map[string]any{"title": "Draft one"}}))
	ptok := srv.hgPreviewToken(srv.hgLoad(), "article", doc, "en", time.Hour)

	c := hgPreviewWSDial(t, base, http.Header{"X-Preview-Token": {ptok}})
	defer c.ws.Close()
	// Two reads on the same socket: each one resolves the preview credential again.
	for _, id := range []string{"q1", "q2"} {
		c.send(hgPreviewWSQuery(id, doc))
		if m := c.recv(); m["type"] != "next" || m["id"] != id || !strings.Contains(hgJSON(m["payload"]), `"title":"Draft one"`) {
			t.Fatalf("%s: %v", id, m)
		}
		if m := c.recv(); m["type"] != "complete" || m["id"] != id {
			t.Fatalf("%s complete: %v", id, m)
		}
	}

	hgPreviewRotateSecret(t, srv)
	// The same token is refused by REST...
	if r := hgCall(t, base, "GET", "/articles/"+doc+"?status=draft", ptok, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("REST with the old preview token: %d %s", r.Code, r.Raw)
	}
	// ...and on the open socket: no next and no error message for the operation, the connection
	// closes instead.
	c.send(hgPreviewWSQuery("q3", doc))
	if m := c.recv(); m != nil {
		t.Fatalf("an operation ran with a stale preview token: %v", m)
	}
}

// A preview token stops working on an open socket when it expires.
func TestHeadlessGoGraphQLWebSocketPreviewExpiry(t *testing.T) {
	base, _, srv := hgSite(t)
	hgModel(t, srv)
	full := hgNewToken(t, srv, &hgToken{Name: "Full", Kind: "full-access"})
	doc := hgDocOf(t, hgCall(t, base, "POST", "/articles", full, map[string]any{"data": map[string]any{"title": "Draft three"}}))
	// The token expires at a whole second: computing exp before signing gives the earliest possible
	// one, so waiting for the next second to start is enough whichever side of a second it fell on.
	exp := time.Now().Add(4 * time.Second).Unix()
	ptok := srv.hgPreviewToken(srv.hgLoad(), "article", doc, "en", 4*time.Second)

	c := hgPreviewWSDial(t, base, http.Header{"Authorization": {"Bearer " + ptok}})
	defer c.ws.Close()
	c.send(hgPreviewWSQuery("e1", doc))
	if m := c.recv(); m["type"] != "next" || !strings.Contains(hgJSON(m["payload"]), `"title":"Draft three"`) {
		t.Fatalf("preview read: %v", m)
	}
	c.recv() // complete

	for deadline := time.Unix(exp+1, 0); time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond) // the token's expiry second is over
	}
	c.send(hgPreviewWSQuery("e2", doc))
	if m := c.recv(); m != nil {
		t.Fatalf("an operation ran with an expired preview token: %v", m)
	}
}

// The close code is 4403 whichever placement of the upgrade request carried the preview token, and
// no operation is answered first.
func TestHeadlessGoGraphQLWebSocketPreviewCloseCode(t *testing.T) {
	base, _, srv := hgSite(t)
	hgModel(t, srv)
	full := hgNewToken(t, srv, &hgToken{Name: "Full", Kind: "full-access"})
	doc := hgDocOf(t, hgCall(t, base, "POST", "/articles", full, map[string]any{"data": map[string]any{"title": "Draft four"}}))
	ptok := srv.hgPreviewToken(srv.hgLoad(), "article", doc, "en", time.Hour)

	initMsg := `{"type":"connection_init","payload":{}}`
	sub := `{"id":"1","type":"subscribe","payload":{"query":"{ article(documentId: \"` + doc + `\", status: DRAFT) { title } }"}}`
	conns := []struct {
		name string
		raw  *hgWSRaw
	}{}
	for _, c := range []struct {
		name  string
		query string
		hdr   http.Header
	}{
		{"preview header", "", http.Header{"X-Preview-Token": {ptok}}},
		{"authorization header", "", http.Header{"Authorization": {"Bearer " + ptok}}},
		{"query parameter", "?previewToken=" + url.QueryEscape(ptok), nil},
	} {
		// Opened and initialised while the token still works; the secret is rotated below.
		raw := hgDialWSRaw(t, base, c.query, c.hdr)
		raw.send(initMsg)
		if m := raw.waitText(); !strings.Contains(m, `"connection_ack"`) {
			raw.close()
			t.Fatalf("%s: ack: %s", c.name, m)
		}
		conns = append(conns, struct {
			name string
			raw  *hgWSRaw
		}{c.name, raw})
	}
	defer func() {
		for _, c := range conns {
			c.raw.close()
		}
	}()

	hgPreviewRotateSecret(t, srv)
	for _, c := range conns {
		c.raw.send(sub)
		if code := c.raw.waitClose(); code != 4403 {
			t.Errorf("%s: close code %d, want 4403", c.name, code)
		}
		for _, m := range c.raw.texts {
			if strings.Contains(m, `"id":"1"`) {
				t.Errorf("%s: the operation was answered after the token stopped working: %s", c.name, m)
			}
		}
	}
}

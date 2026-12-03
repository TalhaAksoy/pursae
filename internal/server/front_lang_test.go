package server

import (
	"context"
	"strings"
	"testing"
)

// TestFrontHTMLLangFollowsSiteLanguage: without Multi Language a front page's <html lang> is the
// site language (themes print WordPress' lang="en-US" default), with dir="rtl" for right-to-left
// languages; an English site keeps en-US.
func TestFrontHTMLLangFollowsSiteLanguage(t *testing.T) {
	ts, c, srv := newTestServer(t, false)
	base := ts.URL
	installFrontSite(t, base, c, srv)
	ctx := context.Background()
	anon := ts.Client()

	for _, tc := range []struct{ locale, want string }{
		{"", `<html lang="en-US"`},
		{"tr_TR", `<html lang="tr-TR"`},
		{"ar", `<html lang="ar" dir="rtl"`},
	} {
		if err := srv.settings.Set(ctx, map[string]any{"WPLANG": tc.locale}); err != nil {
			t.Fatal(err)
		}
		srv.purgeAll(ctx)
		_, body, _ := get(t, anon, base+"/")
		if !strings.Contains(body, tc.want) {
			i := strings.Index(body, "<html")
			t.Errorf("WPLANG %q: want %s, got %.80s", tc.locale, tc.want, body[max(i, 0):])
		}
	}
}

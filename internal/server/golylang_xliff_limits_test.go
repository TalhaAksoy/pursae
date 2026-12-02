package server

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// pllXLIFFImportSetup installs a site with Pursae Multi Language on, two languages and one English
// post, and returns the client, base URL, server, post id and the XLIFF import nonce.
func pllXLIFFImportSetup(t *testing.T) (*http.Client, string, *Server, int64, string) {
	t.Helper()
	ts, c, srv := testServerBuilderOff(t)
	base := ts.URL
	installAndLogin(t, ts, c)
	golylangToggle(t, c, base, "activate")
	pllAddLanguage(t, c, base, "English", "en_US", "en", "us")
	pllAddLanguage(t, c, base, "Deutsch", "de_DE", "de", "de")
	id, _ := pllCreatePost(t, c, base, "?lang=en", "Garden tips")
	_, strs, _ := get(t, c, base+"/wp-admin/admin?page=mlang_strings")
	if !strings.Contains(strs, `id="pll-xliff-import"`) {
		t.Fatal("no XLIFF import form on Strings translations")
	}
	nonce := regexp.MustCompile(`(?s)id="pll-xliff-import".*?name="_wpnonce" value="([^"]+)"`).FindStringSubmatch(strs)[1]
	return c, base, srv, id, nonce
}

// pllXLIFFImportFile posts data as the XLIFF import form and returns the redirect target.
func pllXLIFFImportFile(t *testing.T, c *http.Client, base, nonce, name string, data []byte) string {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("_wpnonce", nonce)
	_ = mw.WriteField("pll_action", "xliff_import")
	fw, err := mw.CreateFormFile("xliff", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/wp-admin/admin?page=mlang_translate", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("import answered %d, want a redirect", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// pllXLIFFImportMsg is the err= value of an import redirect.
func pllXLIFFImportMsg(t *testing.T, loc string) string {
	t.Helper()
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("redirect %q: %v", loc, err)
	}
	return u.Query().Get("err")
}

// pllXLIFFNestedFile is an XLIFF file for post id whose <body> nests depth groups around units
// trans-units that translate the post's title into German.
func pllXLIFFNestedFile(id int64, depth, units int) []byte {
	var b strings.Builder
	b.Grow(1024 + units*68)
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><xliff version="1.2" xmlns="urn:oasis:names:tc:xliff:document:1.2">` +
		`<file original="post-` + itoa64(id) + `" source-language="en-US" target-language="de-DE"><body>`)
	for i := 0; i < depth; i++ {
		b.WriteString("<group>")
	}
	for i := 0; i < units; i++ {
		b.WriteString(`<trans-unit id="u"><source>Garden tips</source><target>DE:Garden tips</target></trans-unit>`)
	}
	for i := 0; i < depth; i++ {
		b.WriteString("</group>")
	}
	b.WriteString("</body></file></xliff>")
	return []byte(b.String())
}

// A file whose <body> nests more groups than the limit is refused as a whole, and one that stays
// inside the limit is imported as before.
func TestPllXLIFFImportGroupDepth(t *testing.T) {
	c, base, srv, id, nonce := pllXLIFFImportSetup(t)
	ctx := context.Background()

	loc := pllXLIFFImportFile(t, c, base, nonce, "translation-de.xliff", pllXLIFFNestedFile(id, xliffMaxDepth+1, 1))
	if !strings.Contains(loc, "pll_msg=import_error") {
		t.Fatalf("a file nested %d deep was not refused: %s", xliffMaxDepth+1, loc)
	}
	if msg := pllXLIFFImportMsg(t, loc); !strings.Contains(msg, "post-"+itoa64(id)) || !strings.Contains(msg, "17") || !strings.Contains(msg, "16") || !strings.Contains(msg, "group") {
		t.Fatalf("the refusal does not name the file, the depth and its limit: %q", msg)
	}
	if de := srv.pllTranslations(ctx, pllPost, id)["de"]; de != 0 {
		t.Fatalf("a refused file created the translation %d", de)
	}

	loc = pllXLIFFImportFile(t, c, base, nonce, "translation-de.xliff", pllXLIFFNestedFile(id, xliffMaxDepth, 1))
	if !strings.Contains(loc, "pll_msg=xliff_imported&n=1") {
		t.Fatalf("a file nested %d deep was not imported: %s", xliffMaxDepth, loc)
	}
	de := srv.pllTranslations(ctx, pllPost, id)["de"]
	p, err := srv.store.GetPost(ctx, de)
	if de == 0 || err != nil || p.Title != "DE:Garden tips" {
		t.Fatalf("imported translation: %d %+v %v", de, p, err)
	}
}

// A file holding more units than the limit is refused as a whole, and a file holding exactly the
// limit is still read.
func TestPllXLIFFImportUnitCount(t *testing.T) {
	c, base, srv, id, nonce := pllXLIFFImportSetup(t)
	ctx := context.Background()

	loc := pllXLIFFImportFile(t, c, base, nonce, "translation-de.xliff", pllXLIFFNestedFile(id, 1, xliffMaxUnits+1))
	if !strings.Contains(loc, "pll_msg=import_error") {
		t.Fatalf("a file with %d units was not refused: %s", xliffMaxUnits+1, loc)
	}
	if msg := pllXLIFFImportMsg(t, loc); !strings.Contains(msg, "post-"+itoa64(id)) || !strings.Contains(msg, "100001") || !strings.Contains(msg, "100000") || !strings.Contains(msg, "unit") {
		t.Fatalf("the refusal does not name the file, the unit count and its limit: %q", msg)
	}
	if de := srv.pllTranslations(ctx, pllPost, id)["de"]; de != 0 {
		t.Fatalf("a refused file created the translation %d", de)
	}

	doc, err := parseXLIFF(bytes.NewReader(pllXLIFFNestedFile(id, 1, xliffMaxUnits)))
	if err != nil {
		t.Fatalf("a file with %d units was not read: %v", xliffMaxUnits, err)
	}
	if why := doc.Files[0].overLimit(); why != "" {
		t.Fatalf("a file with %d units is past the limits: %s", xliffMaxUnits, why)
	}
	if n := len(doc.Files[0].Body.all()); n != xliffMaxUnits {
		t.Fatalf("units read from a file with %d units: %d", xliffMaxUnits, n)
	}

	loc = pllXLIFFImportFile(t, c, base, nonce, "translation-de.xliff", pllXLIFFNestedFile(id, 1, 1))
	if !strings.Contains(loc, "pll_msg=xliff_imported&n=1") {
		t.Fatalf("a one-unit file was not imported: %s", loc)
	}
	if de := srv.pllTranslations(ctx, pllPost, id)["de"]; de == 0 {
		t.Fatal("a one-unit file created no translation")
	}
}

// A file whose units sit both inside and past the depth limit is skipped whole: none of its units is
// applied, where it used to be applied in part and reported as a successful import.
func TestPllXLIFFImportPartlyTooDeep(t *testing.T) {
	c, base, srv, id, nonce := pllXLIFFImportSetup(t)
	ctx := context.Background()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><xliff version="1.2" xmlns="urn:oasis:names:tc:xliff:document:1.2">` +
		`<file original="post-` + itoa64(id) + `" source-language="en-US" target-language="de-DE"><body>`)
	b.WriteString(`<trans-unit id="a"><source>Garden tips</source><target>DE:Garden tips</target></trans-unit>`)
	for i := 0; i <= xliffMaxDepth; i++ {
		b.WriteString("<group>")
	}
	b.WriteString(`<trans-unit id="b"><source>Other</source><target>DE:Other</target></trans-unit>`)
	for i := 0; i <= xliffMaxDepth; i++ {
		b.WriteString("</group>")
	}
	b.WriteString("</body></file></xliff>")
	loc := pllXLIFFImportFile(t, c, base, nonce, "translation-de.xliff", []byte(b.String()))
	if !strings.Contains(loc, "pll_msg=import_error") {
		t.Fatalf("a file partly past the depth limit was not refused: %s", loc)
	}
	if de := srv.pllTranslations(ctx, pllPost, id)["de"]; de != 0 {
		t.Fatalf("a file partly past the depth limit created the translation %d", de)
	}
}

// In an upload of several <file>s, the one past the limits is skipped and named, and the others are
// imported as before; the admin sees the skipped file and the limit on the Strings screen.
func TestPllXLIFFImportSkipsOnlyTheFilePastTheLimits(t *testing.T) {
	c, base, srv, id, nonce := pllXLIFFImportSetup(t)
	ctx := context.Background()
	other, _ := pllCreatePost(t, c, base, "?lang=en", "Kitchen notes")
	file := func(post int64, depth int, title string) string {
		var b strings.Builder
		b.WriteString(`<file original="post-` + itoa64(post) + `" source-language="en-US" target-language="de-DE"><body>`)
		for i := 0; i < depth; i++ {
			b.WriteString("<group>")
		}
		b.WriteString(`<trans-unit id="t"><source>` + title + `</source><target>DE:` + title + `</target></trans-unit>`)
		for i := 0; i < depth; i++ {
			b.WriteString("</group>")
		}
		b.WriteString("</body></file>")
		return b.String()
	}
	doc := `<?xml version="1.0" encoding="UTF-8"?><xliff version="1.2" xmlns="urn:oasis:names:tc:xliff:document:1.2">` +
		file(id, 0, "Garden tips") + file(other, xliffMaxDepth+1, "Kitchen notes") + `</xliff>`
	loc := pllXLIFFImportFile(t, c, base, nonce, "translation-de.xliff", []byte(doc))
	msg := pllXLIFFImportMsg(t, loc)
	if !strings.Contains(loc, "pll_msg=import_error") || !strings.HasPrefix(msg, "1 items translated") || !strings.Contains(msg, "post-"+itoa64(other)+": its translation units sit 17 groups deep; the limit is 16") {
		t.Fatalf("import of one good and one deep file: %s (%q)", loc, msg)
	}
	de := srv.pllTranslations(ctx, pllPost, id)["de"]
	if p, err := srv.store.GetPost(ctx, de); de == 0 || err != nil || p.Title != "DE:Garden tips" {
		t.Fatalf("the file within the limits was not imported: %d %v", de, err)
	}
	if d := srv.pllTranslations(ctx, pllPost, other)["de"]; d != 0 {
		t.Fatalf("the file past the limits created the translation %d", d)
	}
	_, page, _ := get(t, c, base+loc)
	if !strings.Contains(page, "post-"+itoa64(other)+": its translation units sit 17 groups deep; the limit is 16") {
		t.Errorf("the Strings screen does not show the skipped file and the limit")
	}
}

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"text/template/parse"
	"time"

	"github.com/gin-gonic/gin"

	"wpgo/internal/wp"
)

// templates holds the admin and theme template sets. Each page is a uniquely named
// template ("admin/dashboard", "theme/single"), so one set per area is enough.
//
// The admin set holds only the screens rendered so far: adminFor adds a page (with every template
// it calls) the first time it is rendered. Most sites never open most screens (each plugin brings its
// own, also while it is off), and parsed templates are a large part of the server's memory.
type templates struct {
	s      *Server
	mu     sync.Mutex
	admin  *template.Template
	themes map[string]*template.Template // by theme slug

	adminIdx    *adminIndex     // nil when every admin file is loaded (WebDir: re-read on every request)
	adminLoaded map[string]bool // the admin files in admin
	rebuild     sync.Mutex      // one change of the admin set at a time
}

// adminIndex describes the admin template files, from parsing each one on its own.
type adminIndex struct {
	files   []string            // every file, in parse order
	owner   map[string]string   // template name → the file that defines it
	closure map[string][]string // file → the files its templates need (itself included)
	always  []string            // files loaded from the start: the partials and what they call
}

func newTemplates(s *Server) (*templates, error) {
	t := &templates{s: s}
	if err := t.load(); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *templates) load() error {
	var admin *template.Template
	var idx *adminIndex
	var loaded map[string]bool
	var err error
	if t.s.cfg.WebDir != "" { // templates from disk, re-read on every request: keep them all
		if admin, err = parseTree(t.s.web, "admin/templates", t.adminFuncs()); err != nil {
			return fmt.Errorf("admin templates: %w", err)
		}
	} else {
		t.rebuild.Lock() // not with WebDir: every request reloads there, and must not queue
		defer t.rebuild.Unlock()
		// Every file is parsed here (a broken template still stops the start), but only the partials
		// and the screens already rendered are kept.
		if idx, err = indexAdminTemplates(t.s.web, "admin/templates", t.adminFuncs()); err != nil {
			return fmt.Errorf("admin templates: %w", err)
		}
		loaded = map[string]bool{}
		for _, f := range idx.always {
			loaded[f] = true
		}
		t.mu.Lock()
		for f := range t.adminLoaded { // a reload (theme files changed) keeps the screens in use
			if _, ok := idx.closure[f]; ok {
				for _, g := range idx.closure[f] {
					loaded[g] = true
				}
			}
		}
		t.mu.Unlock()
		if admin, err = parseAdminFiles(t.s.web, idx, loaded, t.adminFuncs()); err != nil {
			return fmt.Errorf("admin templates: %w", err)
		}
	}
	sets := map[string]*template.Template{}
	for _, th := range t.s.themeList() {
		if th.Custom {
			continue
		}
		if th.Package != nil { // a theme package: a broken one is logged, never a reason to fail
			set, err := parsePackageTemplates(t.s.web, "themes/"+th.Slug+"/templates", t.funcs())
			if err != nil {
				log.Printf("theme package %s templates: %v", th.Slug, err)
				continue
			}
			sets[th.Slug] = set
			continue
		}
		set, err := parseTree(t.s.web, "themes/"+th.Slug+"/templates", t.funcs())
		if err != nil {
			return fmt.Errorf("theme %s templates: %w", th.Slug, err)
		}
		sets[th.Slug] = set
	}
	t.mu.Lock()
	t.admin, t.themes = admin, sets
	t.adminIdx, t.adminLoaded = idx, loaded
	t.mu.Unlock()
	return nil
}

// indexAdminTemplates parses each admin file on its own and records which file defines each template
// name and which names each file calls ({{template}} names are constants, so this is complete).
func indexAdminTemplates(fsys fs.FS, dir string, funcs template.FuncMap) (*adminIndex, error) {
	idx := &adminIndex{owner: map[string]string{}, closure: map[string][]string{}}
	calls := map[string][]string{}
	definedIn := map[string][]string{}
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		ft, err := template.New(p).Funcs(funcs).Parse(string(b))
		if err != nil {
			return err
		}
		idx.files = append(idx.files, p)
		for _, x := range ft.Templates() {
			if x.Tree == nil || x.Tree.Root == nil {
				continue
			}
			if x.Name() != p || len(x.Tree.Root.Nodes) > 0 {
				definedIn[x.Name()] = append(definedIn[x.Name()], p)
			}
			calls[p] = append(calls[p], templateCalls(x.Tree.Root)...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A name defined in more than one file: which definition wins depends on the parse order, so those
	// files are always loaded together, in that order.
	pinned := map[string]bool{}
	for name, files := range definedIn {
		idx.owner[name] = files[len(files)-1]
		if len(files) > 1 {
			for _, f := range files {
				pinned[f] = true
			}
		}
	}
	for _, f := range idx.files {
		seen := map[string]bool{f: true}
		queue := []string{f}
		for i := 0; i < len(queue); i++ {
			for _, name := range calls[queue[i]] {
				for _, g := range definedIn[name] {
					if !seen[g] {
						seen[g] = true
						queue = append(queue, g)
					}
				}
			}
		}
		idx.closure[f] = queue
	}
	always := map[string]bool{}
	for _, f := range idx.files {
		if !strings.Contains(f, "/pages/") || pinned[f] {
			for _, g := range idx.closure[f] {
				always[g] = true
			}
		}
	}
	for _, f := range idx.files {
		if always[f] {
			idx.always = append(idx.always, f)
		}
	}
	return idx, nil
}

// templateCalls lists the names of the {{template}} calls under n.
func templateCalls(n parse.Node) []string {
	var out []string
	switch n := n.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, c := range n.Nodes {
				out = append(out, templateCalls(c)...)
			}
		}
	case *parse.TemplateNode:
		out = append(out, n.Name)
	case *parse.IfNode:
		out = append(out, templateCalls(n.List)...)
		out = append(out, templateCalls(n.ElseList)...)
	case *parse.RangeNode:
		out = append(out, templateCalls(n.List)...)
		out = append(out, templateCalls(n.ElseList)...)
	case *parse.WithNode:
		out = append(out, templateCalls(n.List)...)
		out = append(out, templateCalls(n.ElseList)...)
	}
	return out
}

// parseAdminFiles parses the loaded admin files into one set, in the original order.
func parseAdminFiles(fsys fs.FS, idx *adminIndex, loaded map[string]bool, funcs template.FuncMap) (*template.Template, error) {
	root := template.New("").Funcs(funcs)
	for _, p := range idx.files {
		if !loaded[p] {
			continue
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		if _, err := root.New(p).Parse(string(b)); err != nil {
			return nil, err
		}
	}
	return root, nil
}

// adminFor is the admin set to render the template name with: the first render of a screen adds its
// file (and the templates it calls) to the set. An unknown name gets the set as it is, so it fails the
// way it always did ("no such template").
func (t *templates) adminFor(name string) *template.Template {
	if t.s.cfg.WebDir != "" {
		return t.getTheme(false, "")
	}
	t.mu.Lock()
	set, idx, loaded := t.admin, t.adminIdx, t.adminLoaded
	t.mu.Unlock()
	if idx == nil {
		return set
	}
	f, ok := idx.owner[name]
	if !ok || loaded[f] {
		return set
	}
	t.rebuild.Lock()
	defer t.rebuild.Unlock()
	t.mu.Lock()
	set, idx, loaded = t.admin, t.adminIdx, t.adminLoaded
	t.mu.Unlock()
	if idx == nil {
		return set
	}
	if f, ok = idx.owner[name]; !ok || loaded[f] { // added (or reloaded) while this request waited
		return set
	}
	next := make(map[string]bool, len(loaded)+len(idx.closure[f]))
	for g := range loaded {
		next[g] = true
	}
	for _, g := range idx.closure[f] {
		next[g] = true
	}
	ns, err := parseAdminFiles(t.s.web, idx, next, t.adminFuncs())
	if err != nil { // parsed fine at start; should not happen: fall back to every file
		log.Printf("admin templates: loading %s: %v", f, err)
		for _, g := range idx.files {
			next[g] = true
		}
		if ns, err = parseAdminFiles(t.s.web, idx, next, t.adminFuncs()); err != nil {
			log.Printf("admin templates: %v", err)
			return set
		}
	}
	t.mu.Lock()
	t.admin, t.adminLoaded = ns, next
	t.mu.Unlock()
	return ns
}

func parseTree(fsys fs.FS, dir string, funcs template.FuncMap) (*template.Template, error) {
	root := template.New("").Funcs(funcs)
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if _, err := root.New(p).Parse(string(b)); err != nil {
			return err
		}
		return nil
	})
	return root, err
}

func (t *templates) getTheme(theme bool, slug string) *template.Template {
	if t.s.cfg.WebDir != "" {
		if err := t.load(); err != nil {
			log.Printf("template reload: %v", err)
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if theme {
		if set := t.themes[slug]; set != nil {
			return set
		}
		return t.themes[defaultTheme]
	}
	return t.admin
}

func (s *Server) renderAdminTemplate(c *gin.Context, status int, name string, data any) {
	s.renderTemplate(c, status, s.tmpl.adminFor(name), name, data)
}

func (s *Server) renderTemplate(c *gin.Context, status int, set *template.Template, name string, data any) {
	s.renderTemplateFiltered(c, status, set, name, data, false)
}

// renderTemplateFiltered renders a template; site pages (front) also pass Gooike's embed blocking.
func (s *Server) renderTemplateFiltered(c *gin.Context, status int, set *template.Template, name string, data any, front bool) {
	var buf bytes.Buffer
	if err := set.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
		lastRenderError.Store(err.Error())
		c.String(http.StatusInternalServerError, "Template error")
		return
	}
	out := buf.Bytes()
	if bytes.Contains(out, []byte(blockStylesMarker)) { // a theme with per-block core styles (Theme.BlockStyles)
		out = s.blockStylesFor(data, out)
	}
	if !front && strings.HasPrefix(name, "admin/login") && !strings.HasPrefix(name, "admin/login-adminsec") {
		out = s.withLoginLanguageSwitcher(c, out) // wp-login's language dropdown (i18n.go)
	}
	if front {
		out = s.mediaRefreshHTML(c, out) // replaced files' versions and new names, focal points (media_front.go)
		out = s.gooikeFilterPage(c, out) // Gooike: YouTube, Vimeo and Maps iframes wait for consent
	} else {
		out = s.translateAdminPage(c, out) // the admin in the user's language (i18n.go)
	}
	c.Data(status, "text/html; charset=UTF-8", s.asStripVersion(c, s.golylangHTML(c, out)))
}

// funcs are the functions of every template set except the admin's: themes (bundled, packages,
// library previews), ACF blocks and the plugins' own templates. Their setting* functions read only
// the public settings (themeSettingFuncs); adminFuncs adds full access for the core admin screens.
func (t *templates) funcs() template.FuncMap {
	s := t.s
	m := themeTemplateFuncs() // nav_menu, dynamic_sidebar, theme_mod, … (theme_package.go)
	for k, f := range t.coreFuncs(s) {
		m[k] = f
	}
	for k, f := range s.acfgoTemplateFuncs() { // get_field, have_rows, … (acfgo_api.go)
		m[k] = f
	}
	for k, f := range s.golylangTemplateFuncs() { // pll_* template functions
		m[k] = f
	}
	for k, f := range s.gooTemplateFuncs() { // Goocommerce: goo_cart_link, goo_mini_cart, … (goo_theme.go)
		m[k] = f
	}
	for k, f := range s.forumTemplateFuncs() { // Pursae Forum: forum_url, forum_user_menu, … (forum_funcs.go)
		m[k] = f
	}
	return m
}

// adminFuncs are the functions of the core admin templates (web/admin/templates, embedded in the
// binary): funcs with setting* reading any setting, since the option screens show private values.
func (t *templates) adminFuncs() template.FuncMap {
	m := t.funcs()
	for k, f := range t.s.adminSettingFuncs() {
		m[k] = f
	}
	return m
}

// coreFuncs are the functions every template set shares; setting* read the public settings only.
func (t *templates) coreFuncs(s *Server) template.FuncMap {
	m := template.FuncMap{
		"customizerOn":      func() bool { return !s.wbOn() }, // the Customizer is hidden while the Web Builder is active
		"customizeURL":      s.customizeURL,
		"wbThemeBuilderURL": wbThemeBuilderURL,
		"safe":              func(v string) template.HTML { return template.HTML(v) },
		// cspNonce is the nonce attribute of a trusted <script> (csp_nonce.go): <script {{cspNonce}}>.
		"cspNonce": func() template.HTMLAttr { return template.HTMLAttr(strings.TrimSpace(cspNonceAttr())) },
		"kses":     func(v string) template.HTML { return template.HTML(wp.KsesPost(v)) }, // wp_kses_post()
		"safeURL":  func(v string) template.URL { return template.URL(v) },
		"safeAttr": func(v string) template.HTMLAttr {
			return template.HTMLAttr(v)
		},
		"json": func(v any) template.JS {
			b, _ := json.Marshal(v)
			return template.JS(b)
		},
		"date": func(t time.Time, format string) string {
			if format == "" {
				format = s.settings.String("date_format")
			}
			return wp.FormatDate(t.In(s.loc()), format)
		},
		"dateFormat": func() string { return s.settings.String("date_format") },
		"timeFormat": func() string { return s.settings.String("time_format") },
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return strings.Replace(one, "%s", "1", 1)
			}
			return strings.Replace(many, "%s", strconv.Itoa(n), 1)
		},
		"num": func(n any) string {
			switch v := n.(type) {
			case int64:
				return formatNumber(int(v))
			case int:
				return formatNumber(v)
			}
			return fmt.Sprint(n)
		},
		"add": func(a, b int) int { return a + b },
		"sub": func(a, b int) int { return a - b },
		"seq": func(a, b int) []int {
			var out []int
			for i := a; i <= b; i++ {
				out = append(out, i)
			}
			return out
		},
		"query":     func(v string) string { return url.QueryEscape(v) },
		"loginURL":  func() string { return s.loginPath() }, // wp_login_url(): AdminSecGo may move it
		"repeat":    strings.Repeat,
		"contains":  strings.Contains,
		"lower":     strings.ToLower,
		"texturize": func(v string) template.HTML { return template.HTML(wp.Texturize(wp.EscText(v))) },
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m
		},
		"version": func() string { return Version },
		// brandStockLogo: the logo is the stock Pursae mark, drawn inline and animated on the login
		// screens; false when the Hub replaced it with another image (brand_mascot.go).
		"brandStockLogo": s.brandStockLogo,
		"list":           func(v ...string) []string { return v },
		"split":          strings.Split,
		"checklist": func(it checklistItem, idx int, disabled ...bool) template.HTML {
			return checklistHTML(it, idx, disabled...)
		},
		"ucfirst": func(v string) string {
			if v == "" {
				return v
			}
			return strings.ToUpper(v[:1]) + v[1:]
		},
		"trimSlash": func(v string) string { return strings.TrimRight(v, "/") },
	}
	for k, f := range s.themeSettingFuncs() { // setting, settingStr, …: public settings only (theme_template_settings.go)
		m[k] = f
	}
	return m
}

// formatNumber is number_format_i18n() for English: thousands separated by commas.
func formatNumber(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func urlEscape(v string) string { return url.QueryEscape(v) }

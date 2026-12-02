package server

import (
	"fmt"
	"html/template"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"wpgo/web"
)

var templateCallRe = regexp.MustCompile(`\{\{template "([^"]+)"`)

func lazyAdminTemplates(t *testing.T) *templates {
	t.Helper()
	s := &Server{web: web.FS("")}
	tt, err := newTemplates(s)
	if err != nil {
		t.Fatal(err)
	}
	s.tmpl = tt
	return tt
}

// callTree is a template and, recursively, every template it calls, as source text: two sets render a
// name the same way when its call trees are equal.
func callTree(set *template.Template, name string, seen map[string]bool, out *strings.Builder) {
	if seen[name] {
		return
	}
	seen[name] = true
	x := set.Lookup(name)
	if x == nil || x.Tree == nil {
		out.WriteString("MISSING " + name + "\n")
		return
	}
	src := x.Tree.Root.String()
	out.WriteString("== " + name + "\n" + src + "\n")
	// The calls are read from the source text, independently of templateCalls (the code under test).
	var calls []string
	for _, m := range templateCallRe.FindAllStringSubmatch(src, -1) {
		calls = append(calls, m[1])
	}
	sort.Strings(calls)
	for _, c := range calls {
		callTree(set, c, seen, out)
	}
}

// freshAdmin is the template store of a process that has rendered nothing yet, sharing tt's index.
func freshAdmin(t *testing.T, tt *templates) *templates {
	t.Helper()
	loaded := map[string]bool{}
	for _, f := range tt.adminIdx.always {
		loaded[f] = true
	}
	set, err := parseAdminFiles(tt.s.web, tt.adminIdx, loaded, tt.adminFuncs())
	if err != nil {
		t.Fatal(err)
	}
	return &templates{s: tt.s, admin: set, adminIdx: tt.adminIdx, adminLoaded: loaded}
}

// render executes name in set with no data and reports the output, the error or the panic.
func render(set *template.Template, name string) (out string) {
	defer func() {
		if p := recover(); p != nil {
			out = fmt.Sprintf("PANIC %v", p)
		}
	}()
	var b strings.Builder
	if err := set.ExecuteTemplate(&b, name, nil); err != nil {
		return b.String() + "\nERROR " + strings.ReplaceAll(err.Error(), set.Name(), "")
	}
	return b.String()
}

// Every admin template, rendered first thing in a fresh process, comes from a set that has the same
// definition and the same templates under it as the full set (every file, the way the admin set used to
// be built), and renders the same output.
func TestAdminTemplatesOnDemandMatchFullSet(t *testing.T) {
	tt := lazyAdminTemplates(t)
	// Two full sets: executing escapes a set's trees in place, so the one compared as text is never run.
	full, err := parseTree(tt.s.web, "admin/templates", tt.adminFuncs())
	if err != nil {
		t.Fatal(err)
	}
	fullRun, err := parseTree(tt.s.web, "admin/templates", tt.adminFuncs())
	if err != nil {
		t.Fatal(err)
	}
	if tt.adminIdx == nil {
		t.Fatal("no admin index")
	}
	if n, all := len(tt.adminLoaded), len(tt.adminIdx.files); n == 0 || n >= all {
		t.Fatalf("loaded at start: %d of %d files", n, all)
	}
	var names []string
	for _, x := range full.Templates() {
		if x.Name() != "" && x.Tree != nil {
			names = append(names, x.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		set := freshAdmin(t, tt).adminFor(name)
		var want, got strings.Builder
		callTree(full, name, map[string]bool{}, &want)
		callTree(set, name, map[string]bool{}, &got)
		if want.String() != got.String() {
			t.Errorf("%s: the on-demand set differs from the full set", name)
			continue
		}
		if w, g := render(fullRun, name), render(set, name); w != g {
			t.Errorf("%s: renders differently on demand:\nfull: %.300s\non demand: %.300s", name, w, g)
		}
	}
	// Rendering everything in one process ends with every file loaded.
	for _, name := range names {
		tt.adminFor(name)
	}
	if n, all := len(tt.adminLoaded), len(tt.adminIdx.files); n != all {
		t.Errorf("after rendering every template: %d of %d files", n, all)
	}
	// A name no file defines gets the set as it is.
	if set := tt.adminFor("admin/no-such-screen"); set.Lookup("admin/no-such-screen") != nil {
		t.Error("unknown name resolved")
	}
}

// A reload (theme files changed) keeps the admin screens already in use, and can run while screens are
// being added.
func TestAdminTemplatesReloadKeepsScreens(t *testing.T) {
	tt := lazyAdminTemplates(t)
	tt.adminFor("admin/dashboard")
	tt.adminFor("admin/seogo")
	before := map[string]bool{}
	for f := range tt.adminLoaded {
		before[f] = true
	}
	if err := tt.load(); err != nil {
		t.Fatal(err)
	}
	for f := range before {
		if !tt.adminLoaded[f] {
			t.Errorf("reload dropped %s", f)
		}
	}
	if len(tt.adminLoaded) != len(before) {
		t.Errorf("reload changed the loaded files: %d before, %d after", len(before), len(tt.adminLoaded))
	}
	var names []string
	for name := range tt.adminIdx.owner {
		names = append(names, name)
	}
	sort.Strings(names)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := tt.load(); err != nil {
				t.Error(err)
			}
		}()
	}
	for _, name := range names {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if set := tt.adminFor(name); set.Lookup(name) == nil {
				t.Errorf("%s missing from its set", name)
			}
		}(name)
	}
	wg.Wait()
}

// Loading a screen's file brings only what it needs: rendering the dashboard does not parse every
// plugin's screens.
func TestAdminTemplatesOnDemandLoadsOnlyWhatIsUsed(t *testing.T) {
	tt := lazyAdminTemplates(t)
	before := len(tt.adminLoaded)
	if set := tt.adminFor("admin/dashboard"); set.Lookup("admin/dashboard") == nil {
		t.Fatal("dashboard not loaded")
	}
	after := len(tt.adminLoaded)
	if after <= before || after >= len(tt.adminIdx.files) {
		t.Errorf("files loaded: %d at start, %d after the dashboard, %d in all", before, after, len(tt.adminIdx.files))
	}
	if tt.adminLoaded["admin/templates/pages/seogo.html"] {
		t.Error("the dashboard loaded the SEO screens")
	}
}

// No template name is defined in two admin files: with the files loaded on demand, which definition
// wins would depend on what was loaded before (the index keeps such files together, but none should
// exist).
func TestAdminTemplateNamesDefinedOnce(t *testing.T) {
	tt := lazyAdminTemplates(t)
	files := map[string][]string{}
	for _, f := range tt.adminIdx.files {
		set, err := parseAdminFiles(tt.s.web, tt.adminIdx, map[string]bool{f: true}, tt.adminFuncs())
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range set.Templates() {
			if x.Name() != "" && x.Name() != f && x.Tree != nil {
				files[x.Name()] = append(files[x.Name()], f)
			}
		}
	}
	for name, fs := range files {
		if len(fs) > 1 {
			t.Errorf("%q is defined in %v", name, fs)
		}
	}
}

// Screens requested at the same time all get a set that has them.
func TestAdminTemplatesOnDemandConcurrent(t *testing.T) {
	tt := lazyAdminTemplates(t)
	var names []string
	for name, f := range tt.adminIdx.owner {
		if strings.Contains(f, "/pages/") && name == strings.TrimSuffix(strings.TrimPrefix(f, "admin/templates/pages/"), ".html") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		for _, name := range names {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				if set := tt.adminFor(name); set.Lookup(name) == nil {
					t.Errorf("%s missing from its set", name)
				}
			}(name)
		}
	}
	wg.Wait()
}

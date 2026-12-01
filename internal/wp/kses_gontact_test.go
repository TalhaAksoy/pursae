package wp

import (
	"strings"
	"testing"
)

// gontactFormSample is the form template shipped with the Pursae Contact Form plugin: every field
// is wrapped in a plain <label> and the submit line is a form tag.
const gontactFormSample = `<label> Your name
    [text* your-name autocomplete:name] </label>

<label> Your email
    [email* your-email autocomplete:email] </label>

<label> Subject
    [text* your-subject] </label>

<label> Your message (optional)
    [textarea your-message] </label>

[submit "Submit"]`

// A contact form template keeps its labels when it is filtered for an author without
// unfiltered_html: the label markup of the shipped template comes back byte for byte.
func TestKsesGontactFormKeepsFormTemplate(t *testing.T) {
	labels, _, _ := strings.Cut(gontactFormSample, "\n\n[submit")
	if got := KsesGontactForm(labels); got != labels {
		t.Fatalf("KsesGontactForm changed the template's labels:\n%q", got)
	}
	// Form tags are held out of the filter by the plugin (gontactKsesForm); the stored template
	// staying byte for byte the same is checked end to end in TestGontactDefaultTemplateKeepsFieldLabels.
	// The post policy, still used for post content, drops the labels.
	if post := KsesPost(labels); strings.Contains(post, "<label") {
		t.Fatalf("KsesPost kept the labels: %q", post)
	}
}

// The form policy keeps the elements a template groups its fields with and the attribute that ties
// a label to its field.
func TestKsesGontactFormKeepsFieldGroups(t *testing.T) {
	in := `<fieldset><legend>Group</legend><label for="your-name">Name</label></fieldset>`
	if got := KsesGontactForm(in); got != in {
		t.Fatalf("KsesGontactForm changed field groups:\n%q", got)
	}
}

// The form policy still drops markup that does something on its own (scripts, event handlers,
// attributes outside the post list) while keeping the inert markup a form template needs.
func TestKsesGontactFormDropsActiveMarkup(t *testing.T) {
	in := `<script>alert(1)</script><img src=x onerror=alert(2)><b data-x="1">m</b><label>Ad</label>`
	got := KsesGontactForm(in)
	for _, bad := range []string{"<script", "onerror", "data-x"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q kept: %q", bad, got)
		}
	}
	for _, want := range []string{"<b>m</b>", "<label>Ad</label>"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lost: %q", want, got)
		}
	}
}

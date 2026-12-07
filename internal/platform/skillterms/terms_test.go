package skillterms

import (
	"strings"
	"testing"
)

func TestFingerprintMatchesBoundedExactPhrases(t *testing.T) {
	text, err := Text(`<p>Use Python and Machine Learning with C++ and Go.</p><script>hiddensecret</script><p>We go further.</p>`)
	if err != nil {
		t.Fatal(err)
	}
	terms := Fingerprint(text)
	index := map[string]struct{}{}
	for _, term := range terms {
		index[term] = struct{}{}
		if strings.Contains(term, "Python") {
			t.Fatal("raw word persisted")
		}
	}
	for _, skill := range []string{"python", "Machine Learning", "C++", "Go"} {
		if !Match(index, skill) {
			t.Fatalf("missing %q", skill)
		}
	}
	for _, skill := range []string{"hiddensecret", "Java", "learn", "python machine learning with c++"} {
		if Match(index, skill) {
			t.Fatalf("unexpected %q", skill)
		}
	}
	lower := map[string]struct{}{}
	for _, term := range Fingerprint("We go further.") {
		lower[term] = struct{}{}
	}
	if Match(lower, "Go") {
		t.Fatal("lowercase ordinary word matched Go")
	}
	if Match(lower, "go") || Supported("go") {
		t.Fatal("ambiguous lowercase short skill must remain unknown")
	}
	separate := map[string]struct{}{}
	for _, term := range FingerprintMany("data", "science") {
		separate[term] = struct{}{}
	}
	if Match(separate, "data science") {
		t.Fatal("matched a phrase across distinct fields")
	}
	escaped, err := Text(`&amp;lt;p&amp;gt;Python&amp;lt;/p&amp;gt;`)
	if err != nil {
		t.Fatal(err)
	}
	escapedIndex := map[string]struct{}{}
	for _, term := range Fingerprint(escaped) {
		escapedIndex[term] = struct{}{}
	}
	if !Match(escapedIndex, "Python") {
		t.Fatal("escaped provider HTML was not indexed")
	}
}

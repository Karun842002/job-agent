// Package skillterms builds deterministic fingerprints of public posting text.
package skillterms

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"io"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"
)

const maxPhraseWords = 4

var wordPattern = regexp.MustCompile(`[\p{L}\p{N}+#.]+`)

func tokens(text string) []string {
	raw := wordPattern.FindAllString(text, -1)
	out := make([]string, 0, len(raw))
	for _, word := range raw {
		word = strings.TrimRight(word, ".")
		if word == "" {
			continue
		}
		// Very short skills such as Go and R are case-sensitive to avoid matching
		// common lowercase prose. Longer terms compare case-insensitively.
		if utf8.RuneCountInString(word) > 2 {
			word = strings.ToLower(word)
		}
		out = append(out, word)
	}
	return out
}
func digest(words []string) string {
	sum := sha256.Sum256([]byte("job-agent-skill-term-v1\x00" + strings.Join(words, " ")))
	return hex.EncodeToString(sum[:])
}

// Fingerprint indexes consecutive one-to-four-word phrases from public posting
// text. It stores no raw descriptions or candidate profile facts.
func Fingerprint(text string) []string {
	return FingerprintMany(text)
}

// FingerprintMany indexes separate fields without joining phrases across them.
func FingerprintMany(texts ...string) []string {
	seen := make(map[string]struct{})
	for _, text := range texts {
		words := tokens(text)
		for i := range words {
			for n := 1; n <= maxPhraseWords && i+n <= len(words); n++ {
				seen[digest(words[i:i+n])] = struct{}{}
			}
		}
	}
	result := make([]string, 0, len(seen))
	for term := range seen {
		result = append(result, term)
	}
	// Sorting makes persisted observations stable and deduplicates equivalent text.
	sort.Strings(result)
	return result
}

// Match reports whether an exact skill phrase appears among posting terms.
// It returns false for phrases outside the supported one-to-four-word bound.
func Match(index map[string]struct{}, skill string) bool {
	words := tokens(skill)
	if !supported(words) {
		return false
	}
	_, ok := index[digest(words)]
	return ok
}

// Supported reports whether a skill fits the bounded phrase index.
func Supported(skill string) bool {
	return supported(tokens(skill))
}

func supported(words []string) bool {
	if len(words) == 0 || len(words) > maxPhraseWords {
		return false
	}
	// A lowercase single-word short term such as "go" is ordinary prose and
	// cannot safely identify a skill without more context.
	if len(words) == 1 && utf8.RuneCountInString(words[0]) <= 2 && strings.ToLower(words[0]) == words[0] {
		return false
	}
	return true
}

// Text converts provider HTML to plain text without executing or fetching it.
func Text(value string) (string, error) {
	value = html.UnescapeString(html.UnescapeString(value))
	tokenizer := nethtml.NewTokenizer(strings.NewReader(value))
	var out strings.Builder
	skip := false
	for {
		switch tokenizer.Next() {
		case nethtml.ErrorToken:
			if tokenizer.Err() == io.EOF {
				return out.String(), nil
			}
			return "", tokenizer.Err()
		case nethtml.StartTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "script" || string(name) == "style" {
				skip = true
			}
		case nethtml.EndTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "script" || string(name) == "style" {
				skip = false
			}
			out.WriteByte(' ')
		case nethtml.TextToken:
			if !skip {
				out.Write(tokenizer.Text())
				out.WriteByte(' ')
			}
		}
	}
}

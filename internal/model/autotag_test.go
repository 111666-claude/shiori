package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeAutoTagDomain(t *testing.T) {
	t.Run("valid domains", func(t *testing.T) {
		cases := map[string]string{
			"example.org":               "example.org",
			"EXAMPLE.org":               "example.org",
			"  example.org  ":           "example.org",
			"www.example.org":           "example.org",
			"example.org.":              "example.org",
			"example.org:8080":          "example.org",
			"https://example.org":       "example.org",
			"https://www.example.org/":  "example.org",
			"sub.example.org":           "sub.example.org",
			"evil-example.org":          "evil-example.org",
			"http://example.org:8080/x": "example.org",
		}
		for input, expected := range cases {
			got, err := NormalizeAutoTagDomain(input)
			require.NoError(t, err, "input %q", input)
			assert.Equal(t, expected, got, "input %q", input)
		}
	})

	t.Run("invalid domains", func(t *testing.T) {
		cases := []string{
			"",
			"   ",
			"example.org/some/path",
			"example.org?query=1",
			"evil example.org",
			"example..org",
			"-example.org",
			"example.org-",
			"https://",
		}
		for _, input := range cases {
			_, err := NormalizeAutoTagDomain(input)
			assert.Error(t, err, "input %q should be rejected", input)
		}
	})
}

func TestNormalizeAutoTagPathPrefix(t *testing.T) {
	t.Run("valid prefixes", func(t *testing.T) {
		cases := map[string]string{
			"":             "",
			"/":            "",
			"docs":         "/docs",
			"/docs":        "/docs",
			"/docs/":       "/docs",
			"/docs/api/v1": "/docs/api/v1",
		}
		for input, expected := range cases {
			got, err := NormalizeAutoTagPathPrefix(input)
			require.NoError(t, err, "input %q", input)
			assert.Equal(t, expected, got, "input %q", input)
		}
	})

	t.Run("invalid prefixes", func(t *testing.T) {
		for _, input := range []string{"/docs?x=1", "/docs#frag"} {
			_, err := NormalizeAutoTagPathPrefix(input)
			assert.Error(t, err, "input %q should be rejected", input)
		}
	})
}

func TestAutoTagRuleMatchesURL(t *testing.T) {
	rule := AutoTagRule{Domain: "example.org"}

	t.Run("domain matching", func(t *testing.T) {
		cases := map[string]bool{
			"https://example.org/":             true,
			"https://example.org":              true,
			"http://example.org/page":          true,
			"https://www.example.org/":         true,
			"https://sub.example.org/":         true,
			"https://deep.sub.example.org/a/b": true,
			"https://example.org:8080/":        true,
			"https://EXAMPLE.org/":             true,
			"https://evil-example.org/":        false,
			"https://example.org.evil.com/":    false,
			"https://notexample.org/":          false,
			"https://other.org/":               false,
			// Cross-site redirect target hidden in the query string must not
			// trigger the rule: only the bookmark's own host is matched.
			"https://evil-example.org/?next=example.org":  false,
			"https://other.org/redirect?to=example.org/x": false,
			"not a url": false,
		}
		for rawURL, expected := range cases {
			assert.Equal(t, expected, rule.MatchesURL(rawURL), "url %q", rawURL)
		}
	})

	t.Run("path prefix matching", func(t *testing.T) {
		prefixed := AutoTagRule{Domain: "example.org", PathPrefix: "/docs"}
		cases := map[string]bool{
			"https://example.org/docs":              true,
			"https://example.org/docs/":             true,
			"https://example.org/docs/guide":        true,
			"https://example.org/docs/guide?page=1": true,
			"https://sub.example.org/docs/a":        true,
			"https://example.org/":                  false,
			"https://example.org/blog":              false,
			// Segment boundary: "/docsify" must not match prefix "/docs".
			"https://example.org/docsify":         false,
			"https://example.org/docsify/page":    false,
			"https://evil-example.org/docs":       false,
			"https://evil-example.org/docs/guide": false,
		}
		for rawURL, expected := range cases {
			assert.Equal(t, expected, prefixed.MatchesURL(rawURL), "url %q", rawURL)
		}
	})

	t.Run("empty prefix matches every path", func(t *testing.T) {
		assert.True(t, rule.MatchesURL("https://example.org/any/path/at/all"))
	})
}

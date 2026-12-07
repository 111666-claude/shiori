package model

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// AutoTagRule is an administrator-configured rule that automatically attaches
// a tag to bookmarks whose URL matches a normalized domain and an optional
// path prefix. Rules only ever add tags; they never remove or overwrite
// manually assigned tags.
type AutoTagRule struct {
	ID         int    `db:"id"          json:"id"`
	Domain     string `db:"domain"      json:"domain"`
	PathPrefix string `db:"path_prefix" json:"path_prefix"`
	TagID      int    `db:"tag_id"      json:"tag_id"`
	// Version is incremented every time the rule is modified. Batch
	// recalculation is guarded by it (optimistic concurrency): an apply
	// request only runs while the stored version still matches the version
	// the administrator previewed.
	Version int `db:"version" json:"version"`
}

// AutoTagRuleDTO is an AutoTagRule enriched with the name of its tag.
type AutoTagRuleDTO struct {
	AutoTagRule
	TagName string `db:"tag_name" json:"tag_name"`
}

// AutoTagRulePreviewBookmark describes how one bookmark is affected by a rule.
type AutoTagRulePreviewBookmark struct {
	ID            int    `json:"id"`
	URL           string `json:"url"`
	Title         string `json:"title"`
	AlreadyTagged bool   `json:"already_tagged"`
}

// AutoTagRulePreview is the result of previewing a rule against the current
// bookmark collection, before any batch recalculation is started.
type AutoTagRulePreview struct {
	Rule      AutoTagRuleDTO               `json:"rule"`
	Bookmarks []AutoTagRulePreviewBookmark `json:"bookmarks"`
	Total     int                          `json:"total"`
}

// AutoTagRuleApplyResult summarizes a finished batch recalculation.
type AutoTagRuleApplyResult struct {
	RuleID  int `json:"rule_id"`
	Version int `json:"version"`
	Matched int `json:"matched"`
	Applied int `json:"applied"`
	Batches int `json:"batches"`
}

// BookmarkURL is the minimal bookmark projection used for rule matching.
type BookmarkURL struct {
	ID    int    `db:"id"    json:"id"`
	URL   string `db:"url"   json:"url"`
	Title string `db:"title" json:"title"`
}

var autoTagDomainRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// normalizeAutoTagHost normalizes a host name for rule matching: lowercased,
// without port, without a trailing dot and without a leading "www.".
func normalizeAutoTagHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	host = strings.TrimPrefix(host, "www.")
	return host
}

// NormalizeAutoTagDomain validates and normalizes the domain part of a rule.
// It accepts bare domains ("example.org") as well as full URLs
// ("https://example.org/") from which the host is extracted. Anything that
// does not resolve to a valid host name is rejected, so lookalike input such
// as "evil-example.org " or "example.org/path" can never silently create a
// broken or overly broad rule.
func NormalizeAutoTagDomain(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("domain must not be empty")
	}

	// Allow full URLs as input; only the host is kept.
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("invalid domain %q", s)
		}
		s = u.Host
	} else if strings.ContainsAny(s, "/?#@") {
		return "", fmt.Errorf("domain %q must not contain a path, query or userinfo", s)
	}

	// Strip an optional port.
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	} else if i := strings.LastIndex(s, ":"); i >= 0 && !strings.Contains(s, "]") {
		s = s[:i]
	}

	s = normalizeAutoTagHost(s)
	if s == "" || !autoTagDomainRegex.MatchString(s) {
		return "", fmt.Errorf("invalid domain %q", s)
	}

	return s, nil
}

// NormalizeAutoTagPathPrefix validates and normalizes the optional path
// prefix of a rule. An empty prefix (or "/") matches every path. Prefixes are
// stored without a trailing slash and always start with "/".
func NormalizeAutoTagPathPrefix(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "/" {
		return "", nil
	}
	if strings.ContainsAny(s, "?#") {
		return "", fmt.Errorf("path prefix %q must not contain a query or fragment", s)
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	s = strings.TrimRight(s, "/")
	return s, nil
}

// MatchesURL reports whether the rule applies to the given bookmark URL.
//
// Matching is done exclusively on the bookmark's own URL: the normalized host
// must equal the rule domain or be a subdomain of it, and the path must match
// the optional prefix on a segment boundary. This guarantees that lookalike
// domains ("evil-example.org", "example.org.evil.com") and cross-site
// redirect targets hidden in the query string ("?next=example.org") never
// trigger the rule.
func (r AutoTagRule) MatchesURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}

	host := normalizeAutoTagHost(u.Hostname())
	if host != r.Domain && !strings.HasSuffix(host, "."+r.Domain) {
		return false
	}

	if r.PathPrefix == "" {
		return true
	}

	p := u.Path
	if p == "" {
		p = "/"
	}
	return p == r.PathPrefix || strings.HasPrefix(p, r.PathPrefix+"/")
}

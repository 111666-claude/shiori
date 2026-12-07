package domains_test

import (
	"context"
	"sort"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tagNames returns the sorted tag names of a bookmark.
func tagNames(t *testing.T, ctx context.Context, deps interface {
	Database() model.DB
}, bookmarkID int,
) []string {
	t.Helper()
	book, exists, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
	require.NoError(t, err)
	require.True(t, exists)

	names := []string{}
	for _, tag := range book.Tags {
		names = append(names, tag.Name)
	}
	sort.Strings(names)
	return names
}

func TestAutoTagRules(t *testing.T) {
	ctx := context.Background()
	logger := logrus.New()

	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	db := deps.Database()
	rulesDomain := deps.Domains().AutoTagRules()
	tagsDomain := deps.Domains().Tags()

	createTag := func(name string) model.TagDTO {
		tag, err := tagsDomain.CreateTag(ctx, model.TagDTO{Tag: model.Tag{Name: name}})
		require.NoError(t, err)
		return tag
	}

	researchTag := createTag("research")
	docsTag := createTag("docs")
	evilTag := createTag("evil")

	// Rules: the domain is normalized on creation (case, scheme, www).
	ruleResearch, err := rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
		AutoTagRule: model.AutoTagRule{Domain: "https://WWW.EXAMPLE.org/", TagID: researchTag.ID},
	})
	require.NoError(t, err)
	assert.Equal(t, "example.org", ruleResearch.Domain)
	assert.Equal(t, 1, ruleResearch.Version)

	ruleDocs, err := rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
		AutoTagRule: model.AutoTagRule{Domain: "example.org", PathPrefix: "docs", TagID: docsTag.ID},
	})
	require.NoError(t, err)
	assert.Equal(t, "/docs", ruleDocs.PathPrefix)

	_, err = rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
		AutoTagRule: model.AutoTagRule{Domain: "evil-example.org", TagID: evilTag.ID},
	})
	require.NoError(t, err)

	// Bookmarks are auto-tagged on creation. Three distinct paths on
	// example.org are checked: "/", "/docs/..." and "/blog/...".
	bookmarks := map[string]model.BookmarkDTO{}
	for _, bm := range []model.BookmarkDTO{
		{URL: "https://example.org/", Title: "root"},
		{URL: "https://example.org/docs", Title: "docs index"},
		{URL: "https://example.org/docs/guide?page=1", Title: "docs guide"},
		{URL: "https://example.org/blog/post", Title: "blog"},
		{URL: "https://evil-example.org/", Title: "evil root"},
		{URL: "https://evil-example.org/docs/guide", Title: "evil docs"},
		{URL: "https://sub.example.org/docs", Title: "subdomain docs"},
		{URL: "https://example.org.evil.com/", Title: "suffix attack"},
		{URL: "https://evil-example.org/?next=example.org", Title: "cross-site redirect"},
		{URL: "https://www.example.org/docs/", Title: "www docs"},
		{URL: "https://EXAMPLE.org:8080/other", Title: "uppercase with port"},
	} {
		saved, err := db.SaveBookmarks(ctx, true, bm)
		require.NoError(t, err, "saving %s", bm.URL)
		require.Len(t, saved, 1)
		bookmarks[bm.URL] = saved[0]
	}

	t.Run("tag sets after creation", func(t *testing.T) {
		cases := map[string][]string{
			"https://example.org/":                       {"research"},
			"https://example.org/docs":                   {"docs", "research"},
			"https://example.org/docs/guide?page=1":      {"docs", "research"},
			"https://example.org/blog/post":              {"research"},
			"https://evil-example.org/":                  {"evil"},
			"https://evil-example.org/docs/guide":        {"evil"},
			"https://sub.example.org/docs":               {"docs", "research"},
			"https://example.org.evil.com/":              {},
			"https://evil-example.org/?next=example.org": {"evil"},
			"https://www.example.org/docs/":              {"docs", "research"},
			"https://EXAMPLE.org:8080/other":             {"research"},
		}
		for rawURL, expected := range cases {
			assert.Equal(t, expected, tagNames(t, ctx, deps, bookmarks[rawURL].ID),
				"bookmark %s", rawURL)
		}
	})

	t.Run("manual tags are preserved on create and update", func(t *testing.T) {
		// Tags are submitted by name, as the web UI does on creation.
		saved, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{
			URL:   "https://example.org/manual",
			Title: "manual",
			Tags:  []model.TagDTO{{Tag: model.Tag{Name: "manual"}}},
		})
		require.NoError(t, err)
		book := saved[0]
		assert.Equal(t, []string{"manual", "research"}, tagNames(t, ctx, deps, book.ID))

		// Update the bookmark sending only the manual tag (with its ID, as
		// the web UI does): the manual tag must survive and the auto tag must
		// be re-applied exactly once.
		existing, exists, err := db.GetBookmark(ctx, book.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		book.Tags = existing.Tags
		_, err = db.SaveBookmarks(ctx, false, book)
		require.NoError(t, err)
		assert.Equal(t, []string{"manual", "research"}, tagNames(t, ctx, deps, book.ID))
	})

	t.Run("rule with invalid domain or unknown tag is rejected", func(t *testing.T) {
		_, err := rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
			AutoTagRule: model.AutoTagRule{Domain: "evil example.org", TagID: researchTag.ID},
		})
		require.Error(t, err)

		_, err = rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
			AutoTagRule: model.AutoTagRule{Domain: "example.org", TagID: 99999},
		})
		require.ErrorIs(t, err, model.ErrTagNotFound)
	})

	t.Run("preview then apply with version condition", func(t *testing.T) {
		blogTag := createTag("blog")
		rule, err := rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
			AutoTagRule: model.AutoTagRule{Domain: "example.org", PathPrefix: "/blog", TagID: blogTag.ID},
		})
		require.NoError(t, err)

		// Preview: exactly the /blog bookmark is affected, not yet tagged.
		preview, err := rulesDomain.PreviewRule(ctx, rule.ID)
		require.NoError(t, err)
		require.Equal(t, 1, preview.Total)
		require.Len(t, preview.Bookmarks, 1)
		assert.Equal(t, "https://example.org/blog/post", preview.Bookmarks[0].URL)
		assert.False(t, preview.Bookmarks[0].AlreadyTagged)
		assert.Equal(t, rule.Version, preview.Rule.Version)

		// Applying with a stale version is rejected and changes nothing.
		_, err = rulesDomain.ApplyRule(ctx, rule.ID, rule.Version+1)
		require.ErrorIs(t, err, model.ErrAutoTagRuleVersionConflict)
		assert.Equal(t, []string{"research"},
			tagNames(t, ctx, deps, bookmarks["https://example.org/blog/post"].ID))

		// Applying with the previewed version tags exactly the previewed set.
		result, err := rulesDomain.ApplyRule(ctx, rule.ID, preview.Rule.Version)
		require.NoError(t, err)
		assert.Equal(t, 1, result.Matched)
		assert.Equal(t, 1, result.Applied)
		assert.Equal(t, []string{"blog", "research"},
			tagNames(t, ctx, deps, bookmarks["https://example.org/blog/post"].ID))

		// A second apply is idempotent: nothing left to do.
		result, err = rulesDomain.ApplyRule(ctx, rule.ID, rule.Version)
		require.NoError(t, err)
		assert.Equal(t, 0, result.Applied)
	})

	t.Run("rule update invalidates previewed version", func(t *testing.T) {
		preview, err := rulesDomain.PreviewRule(ctx, ruleDocs.ID)
		require.NoError(t, err)

		// Modify the rule after the preview was generated.
		updated, err := rulesDomain.UpdateRule(ctx, model.AutoTagRuleDTO{
			AutoTagRule: model.AutoTagRule{
				ID:         ruleDocs.ID,
				Domain:     "example.org",
				PathPrefix: "/docs/guide",
				TagID:      docsTag.ID,
			},
		})
		require.NoError(t, err)
		assert.Equal(t, preview.Rule.Version+1, updated.Version)

		// The previously previewed version no longer applies.
		_, err = rulesDomain.ApplyRule(ctx, ruleDocs.ID, preview.Rule.Version)
		require.ErrorIs(t, err, model.ErrAutoTagRuleVersionConflict)

		// The narrowed rule now only matches the /docs/guide bookmark.
		preview, err = rulesDomain.PreviewRule(ctx, ruleDocs.ID)
		require.NoError(t, err)
		require.Equal(t, 1, preview.Total)
		assert.Equal(t, "https://example.org/docs/guide?page=1", preview.Bookmarks[0].URL)
		assert.True(t, preview.Bookmarks[0].AlreadyTagged)
	})

	t.Run("failed batch leaves no partial tags", func(t *testing.T) {
		atomicTag := createTag("atomic")
		rule, err := rulesDomain.CreateRule(ctx, model.AutoTagRuleDTO{
			AutoTagRule: model.AutoTagRule{Domain: "example.org", PathPrefix: "/docs", TagID: atomicTag.ID},
		})
		require.NoError(t, err)

		target := bookmarks["https://example.org/docs"].ID

		// A batch containing a non-existent bookmark must fail (foreign key
		// violation) and roll back entirely: even the valid bookmark in the
		// batch must not keep the tag.
		err = db.ApplyAutoTagRuleBatch(ctx, rule.ID, rule.Version, []int{target, 999999})
		require.Error(t, err)
		assert.NotContains(t, tagNames(t, ctx, deps, target), "atomic")

		// A batch with a stale version fails without touching anything.
		err = db.ApplyAutoTagRuleBatch(ctx, rule.ID, rule.Version+1, []int{target})
		require.ErrorIs(t, err, model.ErrAutoTagRuleVersionConflict)
		assert.NotContains(t, tagNames(t, ctx, deps, target), "atomic")

		// A consistent batch applies cleanly.
		err = db.ApplyAutoTagRuleBatch(ctx, rule.ID, rule.Version, []int{target})
		require.NoError(t, err)
		assert.Contains(t, tagNames(t, ctx, deps, target), "atomic")
	})

	t.Run("deleting a rule keeps existing tags", func(t *testing.T) {
		err := rulesDomain.DeleteRule(ctx, ruleDocs.ID)
		require.NoError(t, err)

		_, err = rulesDomain.GetRule(ctx, ruleDocs.ID)
		require.ErrorIs(t, err, model.ErrNotFound)

		// Tags already applied are manual data now and stay untouched.
		assert.Equal(t, []string{"atomic", "docs", "research"},
			tagNames(t, ctx, deps, bookmarks["https://example.org/docs"].ID))
	})
}

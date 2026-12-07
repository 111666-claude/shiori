package domains

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-shiori/shiori/internal/database"
	"github.com/go-shiori/shiori/internal/model"
)

// autoTagApplyBatchSize is the number of bookmarks whose tags are recalculated
// inside a single transaction. A failing batch is rolled back as a whole, so
// it never leaves a partial set of tags behind.
const autoTagApplyBatchSize = 200

type autoTagRulesDomain struct {
	deps model.Dependencies
}

func NewAutoTagRulesDomain(deps model.Dependencies) model.AutoTagRulesDomain {
	return &autoTagRulesDomain{deps: deps}
}

func (d *autoTagRulesDomain) ListRules(ctx context.Context) ([]model.AutoTagRuleDTO, error) {
	return d.deps.Database().ListAutoTagRules(ctx)
}

func (d *autoTagRulesDomain) GetRule(ctx context.Context, id int) (model.AutoTagRuleDTO, error) {
	rule, exists, err := d.deps.Database().GetAutoTagRule(ctx, id)
	if err != nil {
		return model.AutoTagRuleDTO{}, err
	}
	if !exists {
		return model.AutoTagRuleDTO{}, model.ErrNotFound
	}
	return rule, nil
}

// validateAndNormalize normalizes the rule's domain and path prefix and makes
// sure the referenced tag exists.
func (d *autoTagRulesDomain) validateAndNormalize(ctx context.Context, rule *model.AutoTagRuleDTO) error {
	domain, err := model.NormalizeAutoTagDomain(rule.Domain)
	if err != nil {
		return err
	}
	rule.Domain = domain

	prefix, err := model.NormalizeAutoTagPathPrefix(rule.PathPrefix)
	if err != nil {
		return err
	}
	rule.PathPrefix = prefix

	exists, err := d.deps.Domains().Tags().TagExists(ctx, rule.TagID)
	if err != nil {
		return err
	}
	if !exists {
		return model.ErrTagNotFound
	}

	return nil
}

func (d *autoTagRulesDomain) CreateRule(ctx context.Context, ruleDTO model.AutoTagRuleDTO) (model.AutoTagRuleDTO, error) {
	if err := d.validateAndNormalize(ctx, &ruleDTO); err != nil {
		return model.AutoTagRuleDTO{}, err
	}

	rule, err := d.deps.Database().CreateAutoTagRule(ctx, ruleDTO.AutoTagRule)
	if err != nil {
		return model.AutoTagRuleDTO{}, err
	}

	return d.GetRule(ctx, rule.ID)
}

func (d *autoTagRulesDomain) UpdateRule(ctx context.Context, ruleDTO model.AutoTagRuleDTO) (model.AutoTagRuleDTO, error) {
	if err := d.validateAndNormalize(ctx, &ruleDTO); err != nil {
		return model.AutoTagRuleDTO{}, err
	}

	// Updating the rule bumps its version in the database, which invalidates
	// any preview generated before this change.
	if err := d.deps.Database().UpdateAutoTagRule(ctx, ruleDTO.AutoTagRule); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return model.AutoTagRuleDTO{}, model.ErrNotFound
		}
		return model.AutoTagRuleDTO{}, err
	}

	return d.GetRule(ctx, ruleDTO.ID)
}

func (d *autoTagRulesDomain) DeleteRule(ctx context.Context, id int) error {
	if err := d.deps.Database().DeleteAutoTagRule(ctx, id); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return model.ErrNotFound
		}
		return err
	}
	return nil
}

// matchRule returns the bookmarks (with a flag whether they already carry the
// rule's tag) that the rule currently matches.
func (d *autoTagRulesDomain) matchRule(ctx context.Context, rule model.AutoTagRuleDTO) ([]model.AutoTagRulePreviewBookmark, error) {
	bookmarks, err := d.deps.Database().ListBookmarkURLs(ctx)
	if err != nil {
		return nil, err
	}

	matchedIDs := []int{}
	matched := []model.AutoTagRulePreviewBookmark{}
	for _, b := range bookmarks {
		if !rule.MatchesURL(b.URL) {
			continue
		}
		matchedIDs = append(matchedIDs, b.ID)
		matched = append(matched, model.AutoTagRulePreviewBookmark{
			ID:    b.ID,
			URL:   b.URL,
			Title: b.Title,
		})
	}

	taggedIDs, err := d.deps.Database().GetBookmarkIDsWithTag(ctx, rule.TagID, matchedIDs)
	if err != nil {
		return nil, err
	}
	tagged := make(map[int]struct{}, len(taggedIDs))
	for _, id := range taggedIDs {
		tagged[id] = struct{}{}
	}
	for i := range matched {
		if _, ok := tagged[matched[i].ID]; ok {
			matched[i].AlreadyTagged = true
		}
	}

	return matched, nil
}

func (d *autoTagRulesDomain) PreviewRule(ctx context.Context, id int) (model.AutoTagRulePreview, error) {
	rule, err := d.GetRule(ctx, id)
	if err != nil {
		return model.AutoTagRulePreview{}, err
	}

	matched, err := d.matchRule(ctx, rule)
	if err != nil {
		return model.AutoTagRulePreview{}, err
	}

	return model.AutoTagRulePreview{
		Rule:      rule,
		Bookmarks: matched,
		Total:     len(matched),
	}, nil
}

func (d *autoTagRulesDomain) ApplyRule(ctx context.Context, id int, version int) (model.AutoTagRuleApplyResult, error) {
	rule, err := d.GetRule(ctx, id)
	if err != nil {
		return model.AutoTagRuleApplyResult{}, err
	}

	// Fail fast before doing any work if the rule was modified since the
	// preview the administrator is acting on. Every batch re-checks the
	// version inside its transaction as well.
	if rule.Version != version {
		return model.AutoTagRuleApplyResult{}, model.ErrAutoTagRuleVersionConflict
	}

	matched, err := d.matchRule(ctx, rule)
	if err != nil {
		return model.AutoTagRuleApplyResult{}, err
	}

	result := model.AutoTagRuleApplyResult{
		RuleID:  id,
		Version: version,
		Matched: len(matched),
	}

	pending := []int{}
	for _, b := range matched {
		if !b.AlreadyTagged {
			pending = append(pending, b.ID)
		}
	}

	for start := 0; start < len(pending); start += autoTagApplyBatchSize {
		end := min(start+autoTagApplyBatchSize, len(pending))
		batch := pending[start:end]

		if err := d.deps.Database().ApplyAutoTagRuleBatch(ctx, id, version, batch); err != nil {
			// The failed batch was rolled back by the database layer; batches
			// committed earlier stay applied.
			return result, fmt.Errorf("failed to apply auto tag rule batch (%d bookmarks already applied): %w",
				result.Applied, err)
		}

		result.Applied += len(batch)
		result.Batches++
	}

	return result, nil
}

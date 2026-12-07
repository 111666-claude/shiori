package model

import "errors"

var (
	ErrBookmarkNotFound  = errors.New("bookmark not found")
	ErrBookmarkInvalidID = errors.New("invalid bookmark ID")
	ErrTagNotFound       = errors.New("tag not found")

	ErrUnauthorized  = errors.New("unauthorized user")
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")

	// ErrAutoTagRuleVersionConflict is returned when a batch recalculation is
	// requested for a rule version that no longer matches the stored one,
	// i.e. the rule was modified after the preview was generated.
	ErrAutoTagRuleVersionConflict = errors.New("auto tag rule was modified, preview again")
)

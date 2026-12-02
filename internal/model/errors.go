package model

import "errors"

var (
	ErrBookmarkNotFound      = errors.New("bookmark not found")
	ErrBookmarkInvalidID     = errors.New("invalid bookmark ID")
	ErrBookmarkAlreadyExists = errors.New("bookmark already exists")
	// ErrBookmarkVersionConflict is returned when a bookmark update carries an
	// optimistic version precondition (ExpectedVersion) that does not match the
	// version currently stored in the database. The update transaction is
	// rolled back, so neither the bookmark nor its tags are modified.
	ErrBookmarkVersionConflict = errors.New("bookmark version conflict")
	ErrTagNotFound             = errors.New("tag not found")
	ErrTagAlreadyExists        = errors.New("tag already exists")

	ErrUnauthorized       = errors.New("unauthorized user")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrNotFound           = errors.New("not found")
	ErrAlreadyExists      = errors.New("already exists")
	ErrPipelineStop       = errors.New("pipeline stop")
)
